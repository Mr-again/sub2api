-- Run inside one transaction after 253_codex_quota_observations.sql.
SET LOCAL lock_timeout = '2s';
CREATE SCHEMA IF NOT EXISTS quota;
CREATE TABLE IF NOT EXISTS quota.policy (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 days integer NOT NULL DEFAULT 180 CHECK(days BETWEEN 1 AND 3650)
);
INSERT INTO quota.policy DEFAULT VALUES ON CONFLICT DO NOTHING;
UPDATE settings SET value=jsonb_set(value::jsonb,'{request_retention_days}','180')::text,
 updated_at=now() WHERE key='ops_runtime_log_config'
 AND coalesce((value::jsonb->>'request_retention_days')::int,90) BETWEEN 1 AND 179;

-- Covers active probes and legacy gateways. Never fail an account update on bad telemetry.
CREATE OR REPLACE FUNCTION quota.observe() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO public.codex_quota_observations(account_id,observed_at,used_pct,resets_at,source)
 VALUES(NEW.id,(NEW.extra->>'codex_usage_updated_at')::timestamptz,
 (NEW.extra->>'codex_7d_used_percent')::float8,(NEW.extra->>'codex_7d_reset_at')::timestamptz,'account');
 RETURN NULL;
EXCEPTION WHEN OTHERS THEN
 RAISE WARNING 'quota observation skipped for % (%)',NEW.id,SQLSTATE;
 RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER quota_updated AFTER UPDATE OF extra ON accounts FOR EACH ROW
 WHEN (NEW.platform='openai' AND NEW.extra ? 'codex_7d_reset_at'
 AND NEW.extra->>'codex_usage_updated_at' IS DISTINCT FROM OLD.extra->>'codex_usage_updated_at')
 EXECUTE FUNCTION quota.observe();

CREATE TABLE IF NOT EXISTS quota.samples (
 account_id bigint, kind text, starts timestamptz, ends timestamptz,
 pct float8, amounts jsonb, PRIMARY KEY(account_id,kind,starts)
);
CREATE TABLE IF NOT EXISTS quota.fits (
 day date, model text, samples int, pct_per_unit float8,
 low float8, high float8, holdout_error float8, PRIMARY KEY(day,model)
);
-- Use observed time, never treat a periodic copy as a new upstream reading.
CREATE OR REPLACE FUNCTION quota.readings(since_ts timestamptz)
RETURNS TABLE(account_id bigint,observed_at timestamptz,used_pct float8,resets_at timestamptz,
 prev_reset timestamptz,prev_pct float8,event text)
LANGUAGE sql STABLE AS $readings$
WITH ordered AS (
 SELECT DISTINCT ON(account_id,observed_at) account_id,observed_at,used_pct,resets_at
 FROM codex_quota_observations WHERE resets_at>observed_at AND observed_at>=since_ts
 ORDER BY account_id,observed_at,source DESC, recorded_at DESC
), neighbors AS (
 SELECT *,max(used_pct) OVER (w RANGE BETWEEN interval '90 seconds' PRECEDING AND CURRENT ROW) before_peak,
 max(used_pct) OVER (w RANGE BETWEEN CURRENT ROW AND interval '90 seconds' FOLLOWING) after_peak,
 lag(resets_at) OVER w prior_reset
 FROM ordered WINDOW w AS (PARTITION BY account_id ORDER BY observed_at)
), smoothed AS (
 SELECT account_id,observed_at,
 CASE WHEN before_peak-used_pct=1 AND after_peak>=before_peak
 AND abs(extract(epoch FROM resets_at-prior_reset))<=300 THEN before_peak ELSE used_pct END used_pct,
 resets_at FROM neighbors
), diffs AS (
 SELECT *, lag(resets_at) OVER w prev_reset,lag(used_pct) OVER w prev_pct
 FROM smoothed WINDOW w AS (PARTITION BY account_id ORDER BY observed_at)
)
SELECT *, CASE WHEN prev_reset IS NULL THEN 'initial'
 WHEN observed_at>=prev_reset-interval '90 seconds' AND resets_at>prev_reset+interval '5 minutes' THEN 'normal'
 WHEN resets_at>prev_reset+interval '5 minutes' AND used_pct<prev_pct THEN 'early'
 WHEN abs(extract(epoch from resets_at-prev_reset))>300 OR used_pct<prev_pct THEN 'anomaly'
 END AS event FROM diffs;
$readings$;
CREATE OR REPLACE VIEW quota.points AS SELECT * FROM quota.readings('-infinity');
CREATE TABLE IF NOT EXISTS quota.progress(account_id bigint PRIMARY KEY, pct float8, seen timestamptz);

CREATE OR REPLACE VIEW quota.cycles AS
WITH marked AS (
 SELECT *,max(observed_at) FILTER(WHERE event IS NOT NULL) OVER
 (PARTITION BY account_id ORDER BY observed_at) starts FROM quota.points
)
SELECT account_id,starts,lead(starts) OVER(PARTITION BY account_id ORDER BY starts) ends,
 max(event) AS reason,min(used_pct) first_pct,max(used_pct) last_pct,
 max(observed_at) last_seen, max(resets_at) expected_reset
 FROM marked GROUP BY account_id,starts;

-- Millions of input-equivalent tokens priced at each request’s own component ratios.
CREATE OR REPLACE VIEW quota.work AS
SELECT account_id,created_at,user_id,coalesce(nullif(upstream_model,''),model) model,
 input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,actual_cost,total_cost,
 CASE WHEN input_cost>0 AND input_tokens>0 THEN
 (input_cost+output_cost+cache_read_cost+cache_creation_cost)*input_tokens/input_cost/1000000
 WHEN input_tokens+output_tokens+cache_read_tokens+cache_creation_tokens=0 THEN 0 END AS units
 FROM usage_logs WHERE account_id IN (SELECT DISTINCT account_id FROM codex_quota_observations);

CREATE OR REPLACE VIEW quota.breakdown AS
SELECT c.account_id,c.starts,c.ends,c.reason,c.first_pct,c.last_pct,u.model,u.user_id,
 count(*) requests,sum(input_tokens) input_tokens,sum(cache_read_tokens) cache_read_tokens,
 sum(cache_creation_tokens) cache_creation_tokens,sum(output_tokens) output_tokens,
 sum(actual_cost) billed,sum(total_cost) base,sum(units) units
 FROM quota.cycles c JOIN quota.work u ON u.account_id=c.account_id
 AND u.created_at>=c.starts AND u.created_at<coalesce(c.ends,now())
 GROUP BY c.account_id,c.starts,c.ends,c.reason,c.first_pct,c.last_pct,u.model,u.user_id;

CREATE OR REPLACE VIEW quota.estimates AS
SELECT b.*, f.samples,f.holdout_error,b.units*f.pct_per_unit estimated_pct,
 CASE WHEN f.pct_per_unit IS NULL THEN 'unattributed' ELSE 'estimated' END attribution
 FROM quota.breakdown b LEFT JOIN quota.fits f ON f.model=b.model AND f.day=(SELECT max(day) FROM quota.fits);

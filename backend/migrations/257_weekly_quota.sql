-- Analytics only. No dependency on the optional sampler at gateway startup.
CREATE SCHEMA IF NOT EXISTS quota;

CREATE TABLE IF NOT EXISTS quota.tier_events (
    id bigserial PRIMARY KEY,
    account_id bigint NOT NULL,
    effective_at timestamptz NOT NULL,
    tier text NOT NULL,
    source text NOT NULL CHECK(source IN ('initial','plan','manual')),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS quota_tier_time ON quota.tier_events(account_id,effective_at DESC,id DESC);

-- Same keys as frontend/src/utils/planType.ts. Preserve future SKUs independently.
CREATE OR REPLACE FUNCTION quota.plan_key(plan text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE k WHEN 'chatgptpro' THEN 'pro' WHEN 'pro200' THEN 'pro'
                  WHEN 'pro100' THEN 'prolite' WHEN 'pro500' THEN 'promax'
                  ELSE coalesce(nullif(k,''),'unknown') END
    FROM (SELECT regexp_replace(lower(plan),'[[:space:]_-]','','g') k) x
$$;

CREATE OR REPLACE FUNCTION quota.capture_tier() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.platform='openai' AND NEW.quota_dimension='global' AND NEW.type IN ('oauth','setup-token') AND
       (TG_OP='INSERT' OR OLD.platform IS DISTINCT FROM NEW.platform OR OLD.type IS DISTINCT FROM NEW.type
        OR quota.plan_key(OLD.credentials->>'plan_type') <> quota.plan_key(NEW.credentials->>'plan_type')) THEN
        INSERT INTO quota.tier_events(account_id,effective_at,tier,source)
        VALUES(NEW.id,clock_timestamp(),quota.plan_key(NEW.credentials->>'plan_type'),'plan');
    END IF;
    RETURN NULL;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'quota tier snapshot skipped for % (%)',NEW.id,SQLSTATE;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS capture_quota_tier ON accounts;
CREATE TRIGGER capture_quota_tier AFTER INSERT OR UPDATE OF credentials,platform,type ON accounts
    FOR EACH ROW EXECUTE FUNCTION quota.capture_tier();

-- Before the first recorded claim, current SKU is an explicit historical assumption.
INSERT INTO quota.tier_events(account_id,effective_at,tier,source)
SELECT id,created_at,quota.plan_key(credentials->>'plan_type'),'initial' FROM accounts a
WHERE platform='openai' AND quota_dimension='global' AND type IN ('oauth','setup-token')
AND NOT EXISTS (SELECT 1 FROM quota.tier_events e WHERE e.account_id=a.id);

CREATE OR REPLACE VIEW quota.tiers AS
SELECT DISTINCT ON (account_id,effective_at) account_id,effective_at,tier,source,id,recorded_at
FROM quota.tier_events e
WHERE source<>'initial' OR NOT EXISTS (
    SELECT 1 FROM quota.tier_events m WHERE m.account_id=e.account_id
      AND m.source='manual' AND m.effective_at<=e.effective_at)
ORDER BY account_id,effective_at,id DESC;

CREATE TABLE IF NOT EXISTS quota.runs (
    id bigserial PRIMARY KEY,
    computed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    starts timestamptz NOT NULL, ends timestamptz NOT NULL,
    event_id bigint NOT NULL, reason text NOT NULL, factors jsonb NOT NULL
);
-- Native and equivalent are fractions of a full weekly allowance. NULL is not zero.
-- Explicit corrections retain the superseded rows for comparison.
CREATE TABLE IF NOT EXISTS quota.hourly (
    run_id bigint NOT NULL REFERENCES quota.runs(id),
    bucket timestamptz NOT NULL, account_id bigint NOT NULL, user_id bigint,
    tier text NOT NULL, model text NOT NULL, segment timestamptz,
    basis text NOT NULL, inferred boolean NOT NULL, requests integer NOT NULL,
    native double precision, equivalent double precision,
    superseded_by bigint REFERENCES quota.runs(id),
    CHECK (requests>=0 AND native>=0 AND equivalent>=0)
);
CREATE INDEX IF NOT EXISTS quota_active_bucket ON quota.hourly(bucket) WHERE superseded_by IS NULL;
CREATE INDEX IF NOT EXISTS quota_run ON quota.hourly(run_id);
CREATE INDEX IF NOT EXISTS quota_superseded ON quota.hourly(superseded_by) WHERE superseded_by IS NOT NULL;

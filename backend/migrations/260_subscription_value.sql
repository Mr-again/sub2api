-- Synthetic traffic never enters usage_logs.
CREATE TABLE IF NOT EXISTS quota.value_settings (
 id integer PRIMARY KEY CHECK(id=1), config jsonb NOT NULL DEFAULT '{}',
 revision bigint NOT NULL DEFAULT 0, updated_at timestamptz NOT NULL DEFAULT now(),
 manual boolean NOT NULL DEFAULT false, paused_until timestamptz, status text NOT NULL DEFAULT ''
);
INSERT INTO quota.value_settings(id) VALUES(1) ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS quota.value_days (
 starts timestamptz PRIMARY KEY, ends timestamptz NOT NULL,
 computed_at timestamptz NOT NULL, samples jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS quota.value_probes (
 id bigserial PRIMARY KEY, tier text NOT NULL, model text NOT NULL,
 account_id bigint NOT NULL, started timestamptz NOT NULL DEFAULT clock_timestamp(),
 ended timestamptz, status text NOT NULL, spent float8 NOT NULL DEFAULT 0,
 requests integer NOT NULL DEFAULT 0, sample jsonb, revision bigint NOT NULL,
 cancelled boolean NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS value_probe_dates ON quota.value_probes(started);
CREATE INDEX IF NOT EXISTS value_probe_accounts ON quota.value_probes(account_id,started);
CREATE TABLE IF NOT EXISTS quota.value_probe_requests (
 probe_id bigint NOT NULL REFERENCES quota.value_probes(id) ON DELETE CASCADE,
 seq integer NOT NULL, ts timestamptz NOT NULL DEFAULT clock_timestamp(),
 tokens jsonb NOT NULL, pct float8, PRIMARY KEY(probe_id,seq)
);

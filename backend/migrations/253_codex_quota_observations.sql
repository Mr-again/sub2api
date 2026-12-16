-- Also installed by deploy/quota for independently upgraded gateways.
CREATE TABLE IF NOT EXISTS codex_quota_observations (
    account_id bigint NOT NULL,
    observed_at timestamptz NOT NULL,
    used_pct double precision NOT NULL CHECK (used_pct BETWEEN 0 AND 100),
    resets_at timestamptz NOT NULL,
    source text NOT NULL,
    request_id text,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS codex_quota_obs_time ON codex_quota_observations(recorded_at);
CREATE INDEX IF NOT EXISTS codex_quota_obs_account ON codex_quota_observations(account_id, observed_at);

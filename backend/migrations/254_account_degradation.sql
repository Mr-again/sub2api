-- The scheduling fence is independent of the administrator's schedulable flag.
CREATE TABLE IF NOT EXISTS account_degradation_states (
    account_id bigint PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    state jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS account_degradation_checks (
    id bigserial PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    detail jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS degradation_account_history ON account_degradation_checks(account_id,id DESC);
CREATE INDEX IF NOT EXISTS degradation_retention ON account_degradation_checks(created_at);

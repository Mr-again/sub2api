-- NULL also covers snapshots produced before token-model estimation was recorded.
ALTER TABLE quota.hourly
    ADD COLUMN IF NOT EXISTS model_segment timestamptz,
    ADD COLUMN IF NOT EXISTS predicted_native double precision CHECK (predicted_native >= 0),
    ADD COLUMN IF NOT EXISTS priced_mtokens double precision CHECK (priced_mtokens >= 0),
    ADD COLUMN IF NOT EXISTS token_mix double precision[],
    ADD COLUMN IF NOT EXISTS token_native double precision[];

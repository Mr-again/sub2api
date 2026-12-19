-- status_code remains the logical failure used for SLA, including in-band
-- stream errors. Historical upstream_status_code values are not verifiable.
ALTER TABLE ops_error_logs
  ADD COLUMN IF NOT EXISTS gateway_http_status smallint,
  ADD COLUMN IF NOT EXISTS inferred_status_code smallint,
  ADD COLUMN IF NOT EXISTS failure_stage text;

-- Numeric zero denotes an unassigned group or direct/unmanaged route.
-- Empty egress_ip denotes an unobserved exit. Never persist proxy URLs.
CREATE TABLE IF NOT EXISTS ops_upstream_egress_metrics (
  minute timestamptz NOT NULL,
  platform text NOT NULL,
  group_id bigint NOT NULL,
  account_id bigint NOT NULL,
  proxy_id bigint NOT NULL,
  model text NOT NULL,
  egress_ip text NOT NULL,
  proxy_name text NOT NULL,
  account_name text NOT NULL,
  attempts bigint NOT NULL,
  limited bigint NOT NULL,
  overloaded bigint NOT NULL,
  other_errors bigint NOT NULL,
  last_429 timestamptz,
  PRIMARY KEY (minute,platform,group_id,account_id,proxy_id,model,egress_ip)
);

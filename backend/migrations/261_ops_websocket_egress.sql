-- Keep the existing HTTP series and unique key intact during rolling upgrades.
CREATE TABLE IF NOT EXISTS ops_ws_egress_metrics
    (LIKE ops_upstream_egress_metrics INCLUDING ALL);

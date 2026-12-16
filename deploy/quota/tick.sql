INSERT INTO codex_quota_observations(account_id,observed_at,used_pct,resets_at,source)
 SELECT id,(extra->>'codex_usage_updated_at')::timestamptz,
 (extra->>'codex_7d_used_percent')::float8,(extra->>'codex_7d_reset_at')::timestamptz,'timer'
 FROM accounts WHERE platform='openai' AND deleted_at IS NULL
 AND extra->>'codex_usage_updated_at' IS NOT NULL AND extra->>'codex_7d_reset_at' IS NOT NULL
 AND extra->>'codex_7d_used_percent' IS NOT NULL
 AND (extra->>'codex_usage_updated_at')::timestamptz>now()-make_interval(days=>(SELECT days FROM quota.policy))
 AND NOT EXISTS (SELECT 1 FROM codex_quota_observations o WHERE o.account_id=accounts.id
 AND source='timer' AND recorded_at>=date_bin('5 minutes',now(),'2000-01-01'));

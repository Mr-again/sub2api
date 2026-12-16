package repository

import (
	"context"
	"encoding/json"
	"time"
)

func (r *usageLogRepository) ModelCostInputs(ctx context.Context, days int) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var data []byte
	err := scanSingleRow(ctx, r.sql, `
WITH bounds AS (SELECT now()-$1 * interval '24 hours' AS since),
accounts_used AS (
 SELECT id,name,p.pct AS progress,p.seen FROM accounts LEFT JOIN quota.progress p ON p.account_id=accounts.id WHERE platform='openai' AND deleted_at IS NULL
 AND EXISTS (SELECT 1 FROM codex_quota_observations WHERE account_id=accounts.id)
), totals AS (
 SELECT account_id,coalesce(nullif(upstream_model,''),model) AS model,
 sum(input_tokens) inputs,sum(output_tokens) outputs,sum(cache_read_tokens) reads,sum(cache_creation_tokens) writes,sum(cache_read_cost*input_tokens/nullif(input_cost,0))/nullif(sum(cache_read_tokens),0) cache_ratio,
 sum(output_cost*input_tokens/nullif(input_cost,0))/nullif(sum(output_tokens),0) output_ratio,
 sum(cache_creation_cost*input_tokens/nullif(input_cost,0))/nullif(sum(cache_creation_tokens),0) write_ratio,
 sum(cache_read_cost*rate_multiplier)*1000000/nullif(sum(cache_read_tokens),0) cache_sale,
 sum(cache_creation_cost*rate_multiplier)*1000000/nullif(sum(cache_creation_tokens),0) write_sale,
 sum(output_cost*rate_multiplier)*1000000/nullif(sum(output_tokens),0) output_sale,
 sum(input_cost*rate_multiplier)*1000000/nullif(sum(input_tokens),0) sale,
 sum(CASE WHEN input_cost>0 AND input_tokens>0 THEN (input_cost+output_cost+cache_read_cost+cache_creation_cost)*input_tokens/input_cost/1000000 ELSE 0 END) units,bool_or((input_tokens=0 OR input_cost=0) AND input_tokens+output_tokens+cache_read_tokens+cache_creation_tokens>0) unpriced,sum(actual_cost) billed,
 sum(input_tokens+output_tokens+cache_read_tokens+cache_creation_tokens) tokens
 FROM usage_logs,bounds WHERE created_at>=since AND created_at<now()
 AND account_id IN (SELECT id FROM accounts_used) GROUP BY 1,2
), samples AS (
 SELECT kind,account_id,starts,ends,pct,amounts FROM quota.samples,bounds
 WHERE ((kind='5' AND pct BETWEEN 5 AND 8) OR (kind='1' AND pct=1)) AND starts>=now()-interval '720 hours' AND ends<=now() AND NOT (amounts ? '__unpriced__')
 AND ends-starts<=interval '24 hours' AND amounts<>'{}'::jsonb
 AND account_id IN (SELECT id FROM accounts_used)
)
SELECT json_build_object('now',now(),'accounts',(SELECT json_agg(a ORDER BY id) FROM accounts_used a),
'totals',(SELECT json_agg(t) FROM totals t),'samples',(SELECT json_agg(s ORDER BY ends) FROM samples s))
`, []any{days}, &data)
	return data, err
}

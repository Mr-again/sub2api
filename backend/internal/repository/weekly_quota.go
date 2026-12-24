package repository

import (
	"context"
	"encoding/json"
	"time"
)

// WeeklyQuota reads a single consistent snapshot. Scope affects only the
// breakdown and stacked trend, never the global ranking or Top 12.
func (r *usageLogRepository) WeeklyQuota(ctx context.Context, start, end time.Time, granularity string, userID int64) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var data []byte
	err := scanSingleRow(ctx, r.sql, `
WITH data AS MATERIALIZED (
  SELECT *, to_char(bucket AT TIME ZONE $3, $4) AS date,
    equivalent * 200 * 12 * 7 / 365 AS pro_usd,
    predicted_native * CASE tier WHEN 'pro' THEN 200 WHEN 'plus' THEN 20 END * 12 * 7 / 365 AS model_usd
  FROM quota.hourly
  WHERE superseded_by IS NULL AND bucket >= $1 AND bucket < $2
), totals AS (
  SELECT user_id, tier, sum(native) native, sum(equivalent) equivalent,
    sum(pro_usd) pro_usd, sum(model_usd) model_usd,
    sum(requests) FILTER (WHERE model_usd IS NOT NULL) model_requests,
    sum(requests) FILTER (WHERE pro_usd IS NOT NULL AND model_usd IS NOT NULL) paired_requests,
    sum(pro_usd) FILTER (WHERE model_usd IS NOT NULL) paired_pro_usd,
    sum(model_usd) FILTER (WHERE pro_usd IS NOT NULL) paired_model_usd,
    sum(requests) requests,
    sum(CASE WHEN native IS NULL THEN requests ELSE 0 END) pending,
    sum(CASE WHEN native IS NOT NULL AND equivalent IS NULL THEN requests ELSE 0 END) unconverted,
    sum(CASE WHEN inferred THEN requests ELSE 0 END) inferred,
    sum(CASE WHEN basis='provisional' THEN requests ELSE 0 END) provisional
  FROM data WHERE user_id IS NOT NULL
  GROUP BY GROUPING SETS ((user_id,tier),(tier))
), ranking AS (
  SELECT user_id, coalesce(nullif(u.username,''),nullif(u.email,''),'#'||user_id,'') AS name,
    sum(pro_usd) pro_usd, sum(model_usd) model_usd, coalesce(sum(model_requests),0) model_requests,
    coalesce(sum(paired_requests),0) paired_requests,sum(paired_pro_usd) paired_pro_usd,sum(paired_model_usd) paired_model_usd,
    json_object_agg(tier,native) AS tiers, sum(equivalent) equivalent, sum(requests) requests,
    sum(pending) pending,sum(unconverted) unconverted,sum(inferred) inferred,sum(provisional) provisional
  FROM totals LEFT JOIN users u ON u.id=totals.user_id GROUP BY user_id,u.username,u.email
), leaders AS (
  SELECT user_id,name FROM ranking WHERE user_id IS NOT NULL AND equivalent IS NOT NULL
  ORDER BY equivalent DESC, user_id LIMIT 12
), top_trend AS (
  SELECT date,d.user_id,name,sum(equivalent) AS equivalent
  FROM data d JOIN leaders USING (user_id) GROUP BY date,d.user_id,name
), trend AS (
  SELECT date,tier,sum(equivalent) AS equivalent FROM data
  WHERE user_id IS NOT NULL AND ($5::bigint=0 OR user_id=$5)
  GROUP BY date,tier
), model_prices AS (
  SELECT tier,model,model_segment,sum(requests) requests,
    coalesce(sum(requests) FILTER (WHERE model_usd IS NOT NULL),0) priced,
    sum(model_usd) usd,sum(model_usd)/nullif(sum(priced_mtokens) FILTER (WHERE model_usd IS NOT NULL),0) usd_per_million,
    sum(token_mix[3]) FILTER (WHERE model_usd IS NOT NULL) / nullif(sum(priced_mtokens) FILTER (WHERE model_usd IS NOT NULL),0) cache_share,
    (CASE tier WHEN 'pro' THEN 200.0 WHEN 'plus' THEN 20.0 END * 84 / 365) *
      sum(token_native[1]) / nullif(sum(token_mix[1]) FILTER (WHERE token_native IS NOT NULL),0) input_price,
    (CASE tier WHEN 'pro' THEN 200.0 WHEN 'plus' THEN 20.0 END * 84 / 365) *
      sum(token_native[2]) / nullif(sum(token_mix[2]) FILTER (WHERE token_native IS NOT NULL),0) output_price,
    (CASE tier WHEN 'pro' THEN 200.0 WHEN 'plus' THEN 20.0 END * 84 / 365) *
      sum(token_native[3]) / nullif(sum(token_mix[3]) FILTER (WHERE token_native IS NOT NULL),0) cache_read_price,
    (CASE tier WHEN 'pro' THEN 200.0 WHEN 'plus' THEN 20.0 END * 84 / 365) *
      sum(token_native[4]) / nullif(sum(token_mix[4]) FILTER (WHERE token_native IS NOT NULL),0) cache_write_price
  FROM data WHERE user_id IS NOT NULL AND ($5=0 OR user_id=$5)
  GROUP BY tier,model,model_segment
), details AS (
  SELECT min(bucket) AS starts,max(bucket) AS ends,segment,tier,model,account_id,
    coalesce(a.name,'#'||account_id) AS account,basis,sum(requests) requests,
    sum(native) AS native,sum(equivalent) AS equivalent,bool_or(inferred) AS inferred
  FROM data d LEFT JOIN accounts a ON a.id=d.account_id
  WHERE $5=0 OR user_id=$5
  GROUP BY segment,tier,model,account_id,a.name,basis,(equivalent IS NOT NULL)
)
SELECT json_build_object(
  'updated_at',(SELECT ends FROM quota.runs WHERE reason<>'replay' ORDER BY id DESC LIMIT 1),
  'summary',(SELECT row_to_json(r) FROM ranking r WHERE user_id IS NULL),
  'model_prices',coalesce((SELECT json_agg(p ORDER BY usd DESC NULLS LAST,tier,model,model_segment) FROM model_prices p),'[]'),
  'ranking',coalesce((SELECT json_agg(r ORDER BY equivalent DESC NULLS LAST,user_id)
                     FROM ranking r WHERE user_id IS NOT NULL),'[]'),
  'top',coalesce((SELECT json_agg(t ORDER BY date,user_id) FROM top_trend t),'[]'),
  'trend',coalesce((SELECT json_agg(t ORDER BY date,tier) FROM trend t),'[]'),
  'details',coalesce((SELECT json_agg(d ORDER BY starts,tier,account_id,model) FROM details d),'[]')
)`, []any{start, end, start.Location().String(), safeDateFormat(granularity), userID}, &data)
	return data, err
}

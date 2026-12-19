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
  SELECT *, to_char(bucket AT TIME ZONE $3, $4) AS date
  FROM quota.hourly
  WHERE superseded_by IS NULL AND bucket >= $1 AND bucket < $2
), totals AS (
  SELECT user_id, tier, sum(native) native, sum(equivalent) equivalent,
    sum(requests) requests,
    sum(CASE WHEN native IS NULL THEN requests ELSE 0 END) pending,
    sum(CASE WHEN native IS NOT NULL AND equivalent IS NULL THEN requests ELSE 0 END) unconverted,
    sum(CASE WHEN inferred THEN requests ELSE 0 END) inferred,
    sum(CASE WHEN basis='provisional' THEN requests ELSE 0 END) provisional
  FROM data WHERE user_id IS NOT NULL
  GROUP BY GROUPING SETS ((user_id,tier),(tier))
), ranking AS (
  SELECT user_id, coalesce(nullif(u.username,''),nullif(u.email,''),'#'||user_id,'') AS name,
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
  'ranking',coalesce((SELECT json_agg(r ORDER BY equivalent DESC NULLS LAST,user_id)
                     FROM ranking r WHERE user_id IS NOT NULL),'[]'),
  'top',coalesce((SELECT json_agg(t ORDER BY date,user_id) FROM top_trend t),'[]'),
  'trend',coalesce((SELECT json_agg(t ORDER BY date,tier) FROM trend t),'[]'),
  'details',coalesce((SELECT json_agg(d ORDER BY starts,tier,account_id,model) FROM details d),'[]')
)`, []any{start, end, start.Location().String(), safeDateFormat(granularity), userID}, &data)
	return data, err
}

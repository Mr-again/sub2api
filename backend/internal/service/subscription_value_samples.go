package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
)

// Read the whole shared pool before testing model purity. Header timestamps
// resolve late log writes, but never duplicate a request on repeated headers.
const valueEventsSQL = `
WITH obs AS MATERIALIZED (
 SELECT account_id,observed_at,used_pct,resets_at,request_id,source,recorded_at
 FROM codex_quota_observations WHERE observed_at >= $1 AND observed_at < $2
), headers AS (
 SELECT account_id,request_id,min(observed_at) ts FROM obs
 WHERE source='header' AND request_id<>'' GROUP BY 1,2 HAVING min(observed_at)=max(observed_at)
), reads AS (
 SELECT DISTINCT ON(account_id,observed_at) account_id,observed_at,used_pct,resets_at
 FROM obs ORDER BY account_id,observed_at,source DESC,recorded_at DESC
), work AS (
 SELECT l.account_id,CASE WHEN abs(extract(epoch from h.ts-l.created_at))<300 THEN h.ts ELSE l.created_at END ts,
 CASE WHEN coalesce(l.service_tier,'') NOT IN ('','default','auto','standard')
 OR l.long_context_billing_applied OR coalesce(l.billing_mode,'') IN ('image','video')
 OR (l.input_tokens+l.output_tokens+l.cache_read_tokens+l.cache_creation_tokens)=0
 THEN '' ELSE coalesce(nullif(l.upstream_model,''),l.model) END model,
 l.input_tokens i,l.output_tokens o,l.cache_read_tokens r,l.cache_creation_tokens w,coalesce(l.request_id,'') rid
 FROM usage_logs l LEFT JOIN headers h ON h.account_id=l.account_id AND h.request_id=l.request_id
 WHERE l.created_at >= $1 - interval '5 minutes' AND l.created_at < $2 + interval '5 minutes'
 AND coalesce(nullif(l.upstream_model,''),l.model) NOT ILIKE '%spark%'
), events AS (
 SELECT account_id,ts,1 kind,model,i,o,r,w,rid,0::float8 pct,0::bigint rst FROM work WHERE ts >= $1 AND ts < $2
 UNION ALL SELECT account_id,observed_at,2,'',0,0,0,0,'',used_pct,extract(epoch from resets_at)::bigint FROM reads
 UNION ALL SELECT account_id,started,0,'',0,0,0,0,'',0,0 FROM quota.value_probes WHERE started>=$1 AND started<$2
 UNION ALL SELECT account_id,ended,3,'',0,0,0,0,'',0,0 FROM quota.value_probes WHERE ended>=$1 AND ended<$2
), tiers AS (
 SELECT account_id,effective_at,lead(effective_at) OVER(PARTITION BY account_id ORDER BY effective_at) until_ts,
 tier,source,recorded_at FROM quota.tiers
)
SELECT e.account_id,ts,kind,model,i,o,r,w,rid,pct,rst,
 CASE WHEN t.source='initial' AND ts<t.recorded_at THEN '' ELSE t.tier END
 FROM events e JOIN tiers t ON e.account_id=t.account_id AND ts>=t.effective_at AND (t.until_ts IS NULL OR ts<t.until_ts)
 JOIN accounts a ON a.id=e.account_id AND a.platform='openai' AND a.quota_dimension='global' AND a.type IN ('oauth','setup-token')
 ORDER BY e.account_id,ts,kind`

type valueEvent struct {
	id               int64
	ts               time.Time
	kind             int
	model, rid, tier string
	tokens           valueTokens
	pct              float64
	reset            int64
}
type valueStream struct {
	prev      valueEvent
	current   valueSample
	bad       bool
	edgeCount int
	seen      map[string]bool
}

func (st *valueStream) push(e valueEvent) *valueSample {
	p := st.prev
	if e.kind == 0 || e.kind == 3 || p.id != 0 && (p.id != e.id || p.tier != e.tier || e.ts.Sub(p.ts) > 6*time.Hour) {
		*st = valueStream{}
	}
	if e.tier != "plus" && e.tier != "pro" {
		*st = valueStream{}
		return nil
	}
	if e.kind == 1 {
		if st.current.Start.IsZero() {
			return nil
		}
		if e.model == "" || st.current.Model != "" && st.current.Model != e.model || e.rid != "" && st.seen[e.rid] {
			st.bad = true
		}
		if e.rid != "" {
			st.seen[e.rid] = true
		}
		st.current.Model = e.model
		st.current.Tokens.add(e.tokens)
		st.current.Requests++
		return nil
	}
	if e.kind != 2 {
		return nil
	}
	p = st.prev
	if e.reset <= e.ts.Unix() {
		*st = valueStream{}
		return nil
	}
	st.prev = e
	if p.id == 0 || e.pct < p.pct || math.Abs(float64(e.reset-p.reset)) > 300 {
		st.current = valueSample{}
		return nil
	}
	if p.pct == e.pct {
		return nil
	}
	s := st.current
	s.Points += e.pct - p.pct
	s.End = e.ts
	// A jump without any new requests cannot safely be attributed to earlier work.
	if !s.Start.IsZero() && !st.bad && s.Requests > st.edgeCount && s.Points < 5 {
		st.edgeCount = s.Requests
		st.current = s
		return nil
	}
	valid := !s.Start.IsZero() && !st.bad && s.Requests > st.edgeCount && s.Points >= 5 && s.Points <= 8
	st.current = valueSample{Account: e.id, Start: e.ts, Tier: e.tier}
	st.bad = false
	st.edgeCount = 0
	st.seen = map[string]bool{}
	if valid {
		return &s
	}
	return nil
}

func (v *SubscriptionValue) natural(ctx context.Context, day time.Time) ([]valueSample, error) {
	end := day.AddDate(0, 0, 1)
	var raw []byte
	var samples []valueSample
	err := v.db.QueryRowContext(ctx, `SELECT samples FROM quota.value_days WHERE starts=$1 AND ends=$2 AND
 (computed_at>now()-interval '5 minutes' OR (ends<now()-interval '1 hour' AND computed_at>now()-interval '6 hours' AND computed_at>ends) OR (ends<now()-interval '7 days' AND computed_at>ends+interval '1 day'))
 AND NOT EXISTS(SELECT FROM quota.tier_events WHERE recorded_at>computed_at AND effective_at<$2)`, day, end).Scan(&raw)
	if err == nil {
		return decodeValueSamples(raw)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	until := time.Now().Add(-90 * time.Second)
	if until.After(end) {
		until = end
	}
	if !until.After(day) {
		return nil, nil
	}
	rows, err := v.db.QueryContext(ctx, valueEventsSQL, day, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var st valueStream
	for rows.Next() {
		var e valueEvent
		if err = rows.Scan(&e.id, &e.ts, &e.kind, &e.model, &e.tokens[0], &e.tokens[1], &e.tokens[2], &e.tokens[3], &e.rid, &e.pct, &e.reset, &e.tier); err != nil {
			return nil, err
		}
		if s := st.push(e); s != nil {
			s.Date = day.Format(time.DateOnly)
			samples = append(samples, *s)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	raw, err = json.Marshal(samples)
	if err != nil {
		return nil, err
	}
	_, err = v.db.ExecContext(ctx, `INSERT INTO quota.value_days(starts,ends,computed_at,samples) VALUES($1,$2,now(),$3)
 ON CONFLICT(starts) DO UPDATE SET ends=excluded.ends,computed_at=now(),samples=excluded.samples`, day, end, string(raw))
	return samples, err
}

func decodeValueSamples(raw []byte) ([]valueSample, error) {
	var samples []valueSample
	err := json.Unmarshal(raw, &samples)
	return samples, err
}

func (v *SubscriptionValue) Report(ctx context.Context, c ValueConfig, day time.Time) (valueReport, error) {
	var all []valueSample
	for offset := -6; offset <= 0; offset++ {
		samples, e := v.natural(ctx, day.AddDate(0, 0, offset))
		if e != nil {
			return valueReport{}, e
		}
		all = append(all, samples...)
	}
	rows, e := v.db.QueryContext(ctx, `SELECT sample FROM quota.value_probes WHERE started >= $1 AND ended < $2 AND sample IS NOT NULL`, day.AddDate(0, 0, -6), day.AddDate(0, 0, 1))
	if e != nil {
		return valueReport{}, e
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var s valueSample
		if e = rows.Scan(&raw); e != nil {
			return valueReport{}, e
		}
		if e = json.Unmarshal(raw, &s); e != nil {
			return valueReport{}, e
		}
		s.Date = s.Start.In(day.Location()).Format(time.DateOnly)
		if s.Date == s.End.In(day.Location()).Format(time.DateOnly) {
			all = append(all, s)
		}
	}
	return buildValueReport(c, day, all), rows.Err()
}

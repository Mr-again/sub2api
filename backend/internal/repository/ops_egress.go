package repository

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type exitEntry struct {
	ip       string
	observed int64
	refresh  time.Time
}
type exitCache struct {
	sync.Mutex
	routes map[[32]byte]exitEntry
	active int
	prober service.ProxyExitInfoProber
}

// Refresh on demand, outside the request path. A probe is an estimate, never
// evidence that a rotating proxy used this IP for a particular request.
func (s *httpUpstreamService) exitSnapshot(route string, now time.Time) exitEntry {
	c := &s.exits
	key := sha256.Sum256([]byte(route))
	c.Lock()
	defer c.Unlock()
	if c.routes == nil {
		c.routes = make(map[[32]byte]exitEntry)
	}
	if v, ok := c.routes[key]; ok && now.Before(v.refresh) {
		return v
	}
	if c.active >= 4 {
		return exitEntry{}
	}
	if len(c.routes) >= 4096 {
		for k, v := range c.routes {
			if !now.Before(v.refresh) {
				delete(c.routes, k)
			}
		}
		if len(c.routes) >= 4096 {
			return exitEntry{}
		}
	}
	if c.prober == nil {
		c.prober = NewProxyExitInfoProber(s.cfg)
	}
	c.active++
	c.routes[key] = exitEntry{refresh: now.Add(time.Minute)}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		info, _, err := c.prober.ProbeProxy(ctx, route)
		c.Lock()
		defer c.Unlock()
		c.active--
		if err != nil || info == nil {
			return
		}
		addr, err := netip.ParseAddr(strings.TrimSpace(info.IP))
		if err != nil || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Zone() != "" {
			return
		}
		at := time.Now()
		c.routes[key] = exitEntry{addr.Unmap().String(), at.UnixMilli(), at.Add(5 * time.Minute)}
	}()
	return exitEntry{}
}
func (s *httpUpstreamService) EgressSnapshot(route string, now time.Time) (string, int64) {
	v := s.exitSnapshot(route, now)
	return v.ip, v.observed
}

func (s *httpUpstreamService) beginEgress(req *http.Request, id int64, route string) func(*http.Response) {
	m, store := service.EgressAttempt(req.Context(), id)
	if store == nil {
		return nil
	}
	now := time.Now()
	v := s.exitSnapshot(route, now)
	service.NoteEgress(req.Context(), v.ip, v.observed)
	m.IP = v.ip
	if route == "" {
		m.ProxyID = 0
		m.ProxyName = "direct/no_proxy"
	} else if m.ProxyID == 0 {
		m.ProxyName = "unknown"
		m.ProxyID = -1
	}
	m.Minute = now.UTC().Truncate(time.Minute)
	m.Attempts = 1
	return func(resp *http.Response) {
		switch {
		case resp == nil:
			m.Other = 1
		case resp.StatusCode == 429:
			if egressUsageLimitReached(resp) {
				m.Other = 1
			} else {
				m.Limited = 1
				m.Last429 = &now
			}
		case resp.StatusCode == 529:
			m.Overloaded = 1
		case resp.StatusCode >= 400:
			m.Other = 1
		}
		store.RecordEgress(m)
	}
}

// Shared with the per-attempt log predicate. Ordinary rate_limit_exceeded
// responses can still indicate throttling, so that code alone is insufficient.
const egressUsageLimitPattern = `(^|[^[:alnum:]_])(the usage limit has been reached|usage_limit_reached)($|[^[:alnum:]_])`

var egressUsageLimitRE = regexp.MustCompile("(?i)" + egressUsageLimitPattern)

func egressUsageLimitReached(resp *http.Response) bool {
	if resp.Body == nil || resp.Body == http.NoBody {
		return false
	}
	// Inspect a bounded prefix and replay it, including any pending read error.
	const limit = 16 << 10
	reader := bufio.NewReaderSize(resp.Body, limit)
	resp.Body = &prefixedReadCloser{Reader: reader, Closer: resp.Body}
	prefix, _ := reader.Peek(limit)
	return egressUsageLimitRE.Match(prefix)
}

type egressBuffer struct {
	sync.Mutex
	flush   sync.Mutex
	rows    map[service.EgressKey]service.EgressMetric
	cleaned time.Time
	dropped int
}

func (r *opsRepository) RecordEgress(m service.EgressMetric) {
	b := &r.egress
	b.Lock()
	defer b.Unlock()
	if b.rows == nil {
		b.rows = make(map[service.EgressKey]service.EgressMetric)
	}
	if len(m.Model) > 256 {
		m.Model = "(oversize)"
	}
	m.Model = strings.ReplaceAll(strings.ToValidUTF8(m.Model, ""), "\x00", "")
	if prev, ok := b.rows[m.EgressKey]; ok {
		m.Attempts += prev.Attempts
		m.Limited += prev.Limited
		m.Overloaded += prev.Overloaded
		m.Other += prev.Other
		if prev.Last429 != nil && (m.Last429 == nil || prev.Last429.After(*m.Last429)) {
			m.Last429 = prev.Last429
		}
	} else if len(b.rows) >= 20000 {
		b.dropped++
		return
	}
	b.rows[m.EgressKey] = m
}

const egressUpsert = `
INSERT INTO ops_upstream_egress_metrics AS m
 (minute,platform,group_id,account_id,proxy_id,model,egress_ip,proxy_name,account_name,attempts,limited,overloaded,other_errors,last_429)
SELECT "Minute","Platform","GroupID","AccountID","ProxyID","Model","IP","ProxyName","AccountName","Attempts","Limited","Overloaded","Other","Last429"
FROM jsonb_to_recordset($1::jsonb) AS x("Minute" timestamptz,"Platform" text,"GroupID" bigint,"AccountID" bigint,"ProxyID" bigint,"Model" text,"IP" text,"ProxyName" text,"AccountName" text,"Attempts" bigint,"Limited" bigint,"Overloaded" bigint,"Other" bigint,"Last429" timestamptz)
ORDER BY 1,2,3,4,5,6,7
` + egressMerge

const egressMerge = `ON CONFLICT(minute,platform,group_id,account_id,proxy_id,model,egress_ip)
DO UPDATE SET attempts=m.attempts+excluded.attempts, limited=m.limited+excluded.limited,
 overloaded=m.overloaded+excluded.overloaded,other_errors=m.other_errors+excluded.other_errors,
 last_429=greatest(m.last_429,excluded.last_429)`

// A full UTC hour is compacted atomically. Its :00 row receives all other
// minutes, so repeated runs and late arrivals do not duplicate counts.
const compactEgress = `
WITH removed AS (
 DELETE FROM ops_upstream_egress_metrics
 WHERE minute < date_trunc('hour',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' - interval '7 days'
 AND extract(minute from minute AT TIME ZONE 'UTC') <> 0
 RETURNING *
)
INSERT INTO ops_upstream_egress_metrics AS m
 (minute,platform,group_id,account_id,proxy_id,model,egress_ip,proxy_name,account_name,attempts,limited,overloaded,other_errors,last_429)
SELECT date_trunc('hour',minute AT TIME ZONE 'UTC') AT TIME ZONE 'UTC',
 platform,group_id,account_id,proxy_id,model,egress_ip,max(proxy_name),max(account_name),
 sum(attempts),sum(limited),sum(overloaded),sum(other_errors),max(last_429)
FROM removed GROUP BY 1,2,3,4,5,6,7 ORDER BY 1,2,3,4,5,6,7
` + egressMerge

// Flush each instance independently of the global metrics leader election.
func (r *opsRepository) FlushEgress() {
	b := &r.egress
	b.flush.Lock()
	defer b.flush.Unlock()
	b.Lock()
	batch, dropped := b.rows, b.dropped
	b.rows = nil
	b.dropped = 0
	b.Unlock()
	if dropped > 0 {
		log.Printf("ops egress buffer full: dropped %d updates", dropped)
	}
	if r.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var httpRows, wsRows []service.EgressMetric
	for _, m := range batch {
		if m.WebSocket {
			wsRows = append(wsRows, m)
		} else {
			httpRows = append(httpRows, m)
		}
	}
	cleanup := time.Since(b.cleaned) > time.Hour
	cleaned := cleanup
	for _, series := range []struct {
		table string
		rows  []service.EgressMetric
	}{
		{"ops_upstream_egress_metrics", httpRows}, {"ops_ws_egress_metrics", wsRows},
	} {
		// All table names come from the fixed list above. Retry only failed writes.
		query := func(sql string) string { return strings.ReplaceAll(sql, "ops_upstream_egress_metrics", series.table) }
		if len(series.rows) > 0 {
			raw, err := json.Marshal(series.rows)
			if err == nil {
				_, err = r.db.ExecContext(ctx, query(egressUpsert), string(raw))
			}
			if err != nil {
				log.Printf("ops egress flush failed: %v", err)
				for _, m := range series.rows {
					r.RecordEgress(m)
				}
				cleaned = false
				continue
			}
		}
		if cleanup {
			if _, err := r.db.ExecContext(ctx, query("DELETE FROM ops_upstream_egress_metrics WHERE minute < now()-interval '90 days'")); err != nil {
				log.Printf("ops egress retention: %v", err)
				cleaned = false
			}
			if _, err := r.db.ExecContext(ctx, query(compactEgress)); err != nil {
				log.Printf("ops egress cleanup: %v", err)
				cleaned = false
			}
		}
	}
	if cleaned {
		b.cleaned = time.Now()
	}
}

func (r *opsRepository) ReadEgress(ctx context.Context, f *service.OpsDashboardFilter, dim, ip string, step int) (*service.EgressReport, error) {
	if dim == "logs" {
		return r.readEgressLogs(ctx, f, ip)
	}
	fields, ok := map[string][2]string{
		"ip":      {"exit_key", "exit_key"},
		"account": {"account_id::text", "account_name"},
		"proxy":   {"proxy_id::text", "proxy_name"},
		"model":   {"model", "model"},
	}[dim]
	if !ok || step < 60 {
		return nil, fmt.Errorf("invalid egress grouping")
	}
	var group int64
	if f.GroupID != nil {
		group = *f.GroupID
	}
	start := f.StartTime.UTC().Truncate(time.Minute)
	if time.Since(start) > 7*24*time.Hour {
		start = start.Truncate(time.Hour)
		step = 3600
	}
	end := f.EndTime.UTC()
	out := &service.EgressReport{Start: start, End: end, Bucket: step, Rows: []service.EgressRow{}, Trend: []service.EgressPoint{}}
	// Only allowlisted expressions enter the SQL. Totals include the full set,
	// even when only the first 500 ranked entries are returned.
	source := "(SELECT * FROM ops_upstream_egress_metrics UNION ALL SELECT * FROM ops_ws_egress_metrics) AS series"
	switch f.UpstreamProtocol {
	case "ws":
		source = "ops_ws_egress_metrics"
	case "http":
		source = "ops_upstream_egress_metrics"
	}
	query := fmt.Sprintf(`
 WITH src AS (
 SELECT *,coalesce(nullif(egress_ip,''), 'unknown') AS exit_key
 FROM %s
 WHERE minute >= $1 AND minute < $2 AND ($3='' OR platform=$3)
 AND ($4::bigint=0 OR group_id=$4)
 AND ($5='' OR coalesce(nullif(egress_ip,''),'unknown')=$5)
 ), ranked AS (
 SELECT %s AS k,max(%s) AS name,sum(attempts) AS calls,sum(limited) AS hits,
 count(distinct account_id) FILTER(WHERE limited>0) AS accounts,max(last_429) AS last
 FROM src GROUP BY 1 HAVING sum(limited)>0 ORDER BY hits DESC,k LIMIT 500
 ), top_ips AS (
 SELECT exit_key FROM src GROUP BY 1 HAVING sum(limited)>0 ORDER BY sum(limited) DESC,1 LIMIT 5
 )
 SELECT 0,'','',coalesce(sum(attempts),0),coalesce(sum(limited),0),
 count(distinct account_id) FILTER(WHERE limited>0),max(last_429),
 count(distinct egress_ip) FILTER(WHERE limited>0 AND egress_ip<>''),NULL::timestamptz FROM src
 UNION ALL SELECT 1,k,name,calls,hits,accounts,last,0,NULL FROM ranked
 UNION ALL SELECT 2,exit_key,'',sum(attempts),sum(limited),0,NULL,0,
 to_timestamp(floor(extract(epoch from minute)/$6::int)*$6)
 FROM src JOIN top_ips USING(exit_key) GROUP BY 2,9
 ORDER BY 1,5 DESC,2`, source, fields[0], fields[1])
	rows, err := r.db.QueryContext(ctx, query, start, end, f.Platform, group, ip, step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind int
		var row service.EgressRow
		var exits int64
		var bucket *time.Time
		if err := rows.Scan(&kind, &row.Key, &row.Name, &row.Attempts, &row.Limited, &row.Accounts, &row.Last, &exits, &bucket); err != nil {
			return nil, err
		}
		switch kind {
		case 0:
			out.Summary = row
			out.Exits = exits
		case 1:
			out.Rows = append(out.Rows, row)
		case 2:
			out.Trend = append(out.Trend, service.EgressPoint{Time: *bucket, IP: row.Key, Attempts: row.Attempts, Limited: row.Limited})
		}
	}
	return out, rows.Err()
}

// Query the attempt array, including requests that eventually succeeded.
// The aggregate table has no request bodies, credentials or request IDs.
func (r *opsRepository) readEgressLogs(ctx context.Context, f *service.OpsDashboardFilter, ip string) (*service.EgressReport, error) {
	var group int64
	if f.GroupID != nil {
		group = *f.GroupID
	}
	out := &service.EgressReport{Rows: []service.EgressRow{}, Trend: []service.EgressPoint{}}
	rows, err := r.db.QueryContext(ctx, `
 SELECT id::text,coalesce(nullif(request_id,''),id::text),created_at
 FROM ops_error_logs e
 WHERE created_at >= $1 AND created_at < $2
 AND ($3::bigint=0 OR group_id=$3)
 AND EXISTS(SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(upstream_errors)='array' THEN upstream_errors ELSE '[]'::jsonb END) ev
 WHERE (CASE WHEN ev->>'stage'='ws_protocol' THEN ev->>'inferred_status_code' ELSE ev->>'upstream_status_code' END)='429'
 AND ($7='' OR ($7='ws')=(coalesce(ev->>'stage','') IN ('ws_protocol','ws_handshake')))
 AND concat_ws(' ',ev->>'message',ev->>'detail',ev->>'upstream_response_body',ev->>'reason') !~* $6
 AND ($4='' OR coalesce(nullif(ev->>'platform',''),e.platform)=$4)
 AND coalesce(nullif(ev->>'egress_ip',''),'unknown')=$5)
 ORDER BY created_at DESC,id DESC LIMIT 50`, f.StartTime, f.EndTime, group, f.Platform, ip, egressUsageLimitPattern, f.UpstreamProtocol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var row service.EgressRow
		if err := rows.Scan(&row.Key, &row.Name, &row.Last); err != nil {
			return nil, err
		}
		out.Rows = append(out.Rows, row)
	}
	return out, rows.Err()
}

package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsEgressAttempts(t *testing.T) {
	r := &opsRepository{}
	ops := service.NewOpsService(r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := ops.WithEgress(context.Background())
	req := httptest.NewRequest("POST", "https://example.com", nil).WithContext(ctx)
	h := &httpUpstreamService{}
	h.exits.routes = map[[32]byte]exitEntry{sha256.Sum256(nil): {ip: "203.0.113.15", refresh: time.Now().Add(time.Hour)}}
	require.Nil(t, h.beginEgress(req, 7, ""))
	for _, id := range []int64{1, 2, 3, 4} {
		service.SelectEgress(ctx, &service.Account{ID: id, Platform: "openai"}, 42, "m")
		status := 429
		if id == 3 {
			status = 200
		}
		body := `{"error":{"code":"rate_limit_exceeded"}}`
		if id == 4 {
			body = `{"error":{"message":"The usage limit has been reached"}}`
		}
		resp := &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
		h.beginEgress(req, id, "")(resp)
		got, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, body, string(got))
		require.NoError(t, resp.Body.Close())
	}
	require.Len(t, r.egress.rows, 4)
	for k, m := range r.egress.rows {
		require.Equal(t, "203.0.113.15", k.IP)
		require.EqualValues(t, 42, k.GroupID)
		require.EqualValues(t, 1, m.Attempts)
		require.Equal(t, k.AccountID <= 2, m.Limited == 1)
		require.Equal(t, k.AccountID <= 2, m.Last429 != nil)
	}
}

func TestOpsEgressPostgres(t *testing.T) {
	socket := os.Getenv("OPS_EGRESS_TEST_SOCKET")
	if socket == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	db, err := sql.Open("postgres", "host="+socket+" port=55491 dbname=postgres sslmode=disable")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, err := os.ReadFile("../../migrations/255_ops_egress.sql")
	require.NoError(t, err)
	_, err = db.Exec("CREATE TEMP TABLE ops_error_logs(id bigint,request_id text,created_at timestamptz,platform text,group_id bigint,upstream_errors jsonb); SET search_path=pg_temp;" + string(ddl))
	require.NoError(t, err)
	wsDDL, err := os.ReadFile("../../migrations/261_ops_websocket_egress.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(wsDDL))
	require.NoError(t, err)
	r := &opsRepository{db: db}
	now := time.Now().UTC().Truncate(time.Minute)
	m := service.EgressMetric{EgressKey: service.EgressKey{Minute: now, Platform: "openai", GroupID: 1, AccountID: 1, ProxyID: 1, Model: "m", IP: "203.0.113.1"}, Attempts: 5, Limited: 1, Last429: &now}
	historical := m
	historical.Minute = now.Add(-8 * 24 * time.Hour).Truncate(time.Hour)
	r.RecordEgress(historical)
	wsHistorical := historical
	wsHistorical.WebSocket = true
	r.RecordEgress(wsHistorical)
	wsHistorical.Minute = wsHistorical.Minute.Add(25 * time.Minute)
	r.RecordEgress(wsHistorical)
	historical.Minute = historical.Minute.Add(20 * time.Minute)
	r.RecordEgress(historical)
	r.RecordEgress(m)
	r.FlushEgress()
	var n, calls int
	require.NoError(t, db.QueryRow("SELECT count(*),sum(attempts) FROM ops_upstream_egress_metrics WHERE minute < now()-interval '7 days'").Scan(&n, &calls))
	require.Equal(t, 1, n)
	require.Equal(t, 10, calls)
	require.NoError(t, db.QueryRow("SELECT count(*),sum(attempts) FROM ops_ws_egress_metrics WHERE minute < now()-interval '7 days'").Scan(&n, &calls))
	require.Equal(t, 1, n)
	require.Equal(t, 10, calls)
	r.RecordEgress(m)
	m.AccountID = 2
	m.ProxyID = 2
	r.RecordEgress(m)
	m.IP = ""
	r.RecordEgress(m)
	m.GroupID = 5
	r.RecordEgress(m)
	m.GroupID = 1
	m.Platform = "other"
	r.RecordEgress(m)
	r.FlushEgress()
	group := int64(1)
	f := &service.OpsDashboardFilter{StartTime: now.Add(-time.Hour), EndTime: now.Add(time.Minute), Platform: "openai", GroupID: &group}
	res, err := r.ReadEgress(context.Background(), f, "ip", "", 60)
	require.NoError(t, err)
	require.Len(t, res.Rows, 2)
	require.Len(t, res.Trend, 2)
	require.EqualValues(t, 1, res.Exits)
	require.EqualValues(t, 4, res.Summary.Limited)
	require.EqualValues(t, 20, res.Summary.Attempts)
	require.EqualValues(t, 2, res.Rows[0].Accounts)
	require.EqualValues(t, 3, res.Rows[0].Limited)
	for dim, n := range map[string]int{"proxy": 2, "account": 2, "model": 1} {
		detail, err := r.ReadEgress(context.Background(), f, dim, "203.0.113.1", 300)
		require.NoError(t, err)
		require.Len(t, detail.Rows, n)
		require.EqualValues(t, 15, detail.Summary.Attempts)
	}
	_, err = db.Exec(`INSERT INTO ops_error_logs VALUES
	 (1,'req',now(),'openai',1,'[{"upstream_status_code":429,"egress_ip":"203.0.113.1"},{"upstream_status_code":429,"egress_ip":"203.0.113.1","message":"The usage limit has been reached"}]'),
	 (2,'quota',now(),'openai',1,'[{"upstream_status_code":429,"egress_ip":"203.0.113.1","detail":"usage_limit_reached"}]')`)
	require.NoError(t, err)
	logs, err := r.ReadEgress(context.Background(), f, "logs", "203.0.113.1", 60)
	require.NoError(t, err)
	require.Len(t, logs.Rows, 1)
	require.Equal(t, "req", logs.Rows[0].Name)
	_, err = db.Exec(`INSERT INTO ops_error_logs VALUES
 (3,'ws',now(),'openai',1,'[{"stage":"ws_protocol","inferred_status_code":429,"egress_ip":"203.0.113.1"}]'),
 (4,'quota-ws',now(),'openai',1,'[{"stage":"ws_protocol","inferred_status_code":429,"reason":"usage_limit_reached","egress_ip":"203.0.113.1"}]')`)
	require.NoError(t, err)
	f.UpstreamProtocol = "ws"
	logs, err = r.ReadEgress(context.Background(), f, "logs", "203.0.113.1", 60)
	require.NoError(t, err)
	require.Len(t, logs.Rows, 1)
	require.Equal(t, "ws", logs.Rows[0].Name)
	m.Platform = "openai"
	m.WebSocket = true
	r.RecordEgress(m)
	r.FlushEgress()
	for protocol, want := range map[string]int64{"": 25, "ws": 5, "http": 20} {
		f.UpstreamProtocol = protocol
		report, err := r.ReadEgress(context.Background(), f, "ip", "", 60)
		require.NoError(t, err)
		require.Equal(t, want, report.Summary.Attempts)
		require.Equal(t, want/5, report.Summary.Limited)
	}

}

type egressProbeStub struct{ wait chan struct{} }

func (p egressProbeStub) ProbeProxy(ctx context.Context, _ string) (*service.ProxyExitInfo, int64, error) {
	select {
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	case <-p.wait:
		return &service.ProxyExitInfo{IP: "203.0.113.72"}, 1, nil
	}
}

func TestOpsEgressLocalHTTPRetry(t *testing.T) {
	// Hold the first probe open: dispatch must not block or invent an exit.
	gate := make(chan struct{})
	client := NewHTTPUpstream(nil).(*httpUpstreamService)
	client.exits.prober = egressProbeStub{wait: gate}
	r := &opsRepository{}
	ops := service.NewOpsService(r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := ops.WithEgress(t.Context())
	service.SelectEgress(ctx, &service.Account{ID: 12, Platform: "openai"}, 42, "m")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/limited" {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	send := func(path string) {
		req, err := http.NewRequestWithContext(ctx, "POST", upstream.URL+path, nil)
		require.NoError(t, err)
		res, err := client.DoWithTLS(req, "", 12, 1, nil)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
	}
	send("/limited")
	close(gate)
	require.Eventually(t, func() bool { return client.exitSnapshot("", time.Now()).ip == "203.0.113.72" }, time.Second, time.Millisecond)
	send("/limited")
	send("/success")
	var total, limited, unknown int64
	for _, m := range r.egress.rows {
		total += m.Attempts
		limited += m.Limited
		if m.IP == "" {
			unknown += m.Limited
		} else {
			require.Equal(t, "203.0.113.72", m.IP)
		}
	}
	require.EqualValues(t, 3, total)
	require.EqualValues(t, 2, limited)
	require.EqualValues(t, 1, unknown)
}

func TestOpsWebSocketTrendPostgres(t *testing.T) {
	socket := os.Getenv("OPS_EGRESS_TEST_SOCKET")
	if socket == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	db, err := sql.Open("postgres", "host="+socket+" port=55491 dbname=postgres sslmode=disable")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TEMP TABLE ops_error_logs(created_at timestamptz default now(),is_count_tokens boolean default false,error_phase text default 'upstream',error_owner text default 'provider',is_business_limited boolean default false,status_code int,upstream_status_code int,inferred_status_code int,failure_stage text);
 INSERT INTO ops_error_logs(status_code,upstream_status_code,inferred_status_code,failure_stage) VALUES
 (429,NULL,429,'ws_protocol'),(101,NULL,529,'ws_protocol'),(101,429,NULL,'ws_handshake'),(429,429,NULL,'http'),(502,200,429,'stream'),(429,429,NULL,NULL);`)
	require.NoError(t, err)
	r := &opsRepository{db: db}
	for protocol, want := range map[string][3]int64{"": {3, 1, 2}, "http": {1, 0, 1}, "ws": {2, 1, 0}} {
		f := &service.OpsDashboardFilter{StartTime: time.Now().Add(-time.Hour), EndTime: time.Now().Add(time.Minute), UpstreamProtocol: protocol}
		trend, err := r.GetErrorTrend(context.Background(), f, 60)
		require.NoError(t, err)
		var got [3]int64
		for _, p := range trend.Points {
			got[0] += p.Upstream429Count
			got[1] += p.Upstream529Count
			got[2] += p.UpstreamErrorCountExcl429529
		}
		require.Equal(t, want, got)
		filter := &service.OpsErrorLogFilter{Phase: "upstream", IncludeRecoveredUpstream: true, UpstreamProtocol: protocol, StatusCodes: []int{429}, Owner: "provider"}
		where, args := buildOpsErrorLogsWhere(filter)
		var n int64
		require.NoError(t, db.QueryRow("SELECT count(*) FROM ops_error_logs e "+where, args...).Scan(&n))
		require.Equal(t, want[0], n)
	}
}

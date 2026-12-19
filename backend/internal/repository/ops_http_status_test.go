package repository

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsHTTPStatusPostgres(t *testing.T) {
	socket := os.Getenv("OPS_EGRESS_TEST_SOCKET")
	if socket == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	db, err := sql.Open("postgres", "host="+socket+" port=55491 dbname=postgres sslmode=disable")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	exec := func(query string) { _, err := db.ExecContext(ctx, query); require.NoError(t, err) }
	// Only create temporary relations, never run the legacy reset migration.
	schema, err := os.ReadFile("../../migrations/033_ops_monitoring_vnext.sql")
	require.NoError(t, err)
	_, cols, ok := strings.Cut(string(schema), "CREATE TABLE IF NOT EXISTS ops_error_logs (")
	require.True(t, ok)
	cols, _, _ = strings.Cut(cols, ");")
	exec("CREATE TEMP TABLE ops_error_logs (" + cols + "); SET search_path=pg_temp;")
	exec(`CREATE TEMP TABLE users(id bigint,email text);
 CREATE TEMP TABLE accounts(id bigint,name text);
 CREATE TEMP TABLE groups(id bigint,name text);
 CREATE TEMP TABLE api_keys(id bigint,name text,deleted_at timestamptz);
 ALTER TABLE ops_error_logs ADD COLUMN is_count_tokens boolean,ADD COLUMN upstream_errors jsonb,
 ADD COLUMN resolved boolean, ADD COLUMN resolved_at timestamptz, ADD COLUMN resolved_by_user_id bigint,
 ADD COLUMN api_key_prefix text, ADD COLUMN inbound_endpoint text, ADD COLUMN upstream_endpoint text,
 ADD COLUMN requested_model text, ADD COLUMN upstream_model text, ADD COLUMN request_type smallint;`)
	migration, err := os.ReadFile("../../migrations/256_ops_http_status.sql")
	require.NoError(t, err)
	exec(string(migration))
	r := &opsRepository{db: db}
	now := time.Now()
	insert := func(stage string, wire, sla, observed, inferred int) int64 {
		id, err := r.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
			ErrorPhase: "upstream", ErrorOwner: "provider", ErrorType: "upstream_error", Severity: "P1", CreatedAt: now,
			FailureStage: stage, GatewayHTTPStatus: wire, StatusCode: sla, UpstreamStatusCode: &observed, InferredStatusCode: inferred,
		})
		require.NoError(t, err)
		return id
	}
	dns := insert("dns", 502, 502, 0, 0)
	stream := insert("stream", 200, 429, 200, 429)
	limit := insert("http", 503, 503, 429, 0)
	legacy := insert("", 0, 502, 429, 0)
	row, err := r.GetErrorLogByID(ctx, dns)
	require.NoError(t, err)
	require.Nil(t, row.UpstreamStatusCode)
	require.Equal(t, 502, row.StatusCode)
	row, err = r.GetErrorLogByID(ctx, stream)
	require.NoError(t, err)
	require.Equal(t, 200, *row.UpstreamStatusCode)
	require.Equal(t, 429, *row.InferredStatusCode)
	require.Equal(t, 200, *row.GatewayHTTPStatus)
	row, err = r.GetErrorLogByID(ctx, legacy)
	require.NoError(t, err)
	require.Nil(t, row.UpstreamStatusCode)
	require.Equal(t, 429, *row.LegacyUpstreamCode)
	filter := &service.OpsErrorLogFilter{IncludeRecoveredUpstream: true, Phase: "upstream", StatusCodes: []int{429}, SortBy: "status_code"}
	list, err := r.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Len(t, list.Errors, 1)
	require.Equal(t, limit, list.Errors[0].ID)
	require.Equal(t, 429, *list.Errors[0].UpstreamStatusCode)
	require.Equal(t, 503, list.Errors[0].StatusCode)
	filter.StatusCodes = []int{502}
	list, err = r.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, list.Errors)
	filter.IncludeRecoveredUpstream = false
	list, err = r.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Len(t, list.Errors, 2)
	start, end := now.Add(-time.Minute), now.Add(time.Minute)
	_, _, sla, _, n, _, err := r.queryErrorCounts(ctx, nil, start, end)
	require.NoError(t, err)
	require.EqualValues(t, 4, sla)
	require.EqualValues(t, 1, n)
	trend, err := r.GetErrorTrend(ctx, &service.OpsDashboardFilter{StartTime: start, EndTime: end}, 60)
	require.NoError(t, err)
	var count int64
	for _, p := range trend.Points {
		count += p.Upstream429Count
	}
	require.EqualValues(t, 1, count)
}

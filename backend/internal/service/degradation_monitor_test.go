//go:build unit

package service

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/degradationwindow"

	_ "github.com/lib/pq"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDegradationTriggers(t *testing.T) {
	c := DefaultDegradationConfig()
	require.NoError(t, c.Validate())
	require.Equal(t, 10, c.Parallel)
	require.Equal(t, 20, c.AlertPercent)
	now := time.Now().UnixMilli()
	var events []degradationSignal
	for id := int64(1); id <= 3; id++ {
		for i := 0; i < 4; i++ {
			events = append(events, degradationSignal{At: now - int64(i)*1000, Account: id, Group: 4, Code: 503})
		}
	}
	stats := degradationStatsFor(c, nil, events, now)
	require.Len(t, stats, 3)
	for _, v := range stats {
		require.True(t, v.Group)
	}
	require.False(t, degradationStatsFor(c, nil, events[:11], now)[1].Group)
	events[11].Group = 5
	require.False(t, degradationStatsFor(c, nil, events, now)[1].Group)
	for _, tc := range []struct {
		count, age int
		want       bool
	}{{4, 0, false}, {5, 1, true}, {8, 4, true}, {12, 14, true}, {12, 16, false}} {
		var list []degradationSignal
		for i := 0; i < tc.count; i++ {
			list = append(list, degradationSignal{At: now - int64(tc.age)*dmMinute, Account: 7, Group: 4, Code: c.Codes[i%3]})
		}
		v := degradationStatsFor(c, nil, list, now)[7]
		s := degradationState{Checked: now - dmDay/2}
		s.plan(c, v, now, false)
		require.Equal(t, tc.want, s.Pending == "anomaly", tc)
	}
	c.AlertPercent = 0
	require.Error(t, c.Validate())
}

func TestDegradationCooldownFollowupAndQuota(t *testing.T) {
	c := DefaultDegradationConfig()
	now := time.Now().UnixMilli()
	s := degradationState{}
	s.finish(c, degradationCheck{At: now, Reason: "anomaly", Result: "ok"})
	s.plan(c, degradationStats{Counts: [3]int{20}, Windows: [3]int{10}}, now+5*dmMinute, false)
	require.Empty(t, s.Pending)
	require.Equal(t, now+60*dmMinute, s.next(c))
	s.plan(c, degradationStats{}, now+60*dmMinute, false)
	require.Equal(t, "followup", s.Pending)
	s.finish(c, degradationCheck{At: now + 60*dmMinute, Reason: "followup", Result: "ok"})
	require.Zero(t, s.FollowAt)
	due := s.Checked + dmDay
	s.plan(c, degradationStats{}, due-1, false)
	require.Empty(t, s.Pending)
	s.plan(c, degradationStats{}, due, true)
	require.True(t, s.Blocked && s.Waiting)
	require.False(t, s.isolated())
	s.plan(c, degradationStats{}, due+1, false)
	require.True(t, s.Blocked && !s.Waiting)
	require.Equal(t, "periodic", s.Pending)
	s.finish(c, degradationCheck{At: due + 2, Reason: "periodic", Result: "quota"})
	reset := time.UnixMilli(due + 60000)
	a := &Account{RateLimitResetAt: &reset}
	require.True(t, waitingDegradationQuota(a, s, time.UnixMilli(due+3)))
	a.Extra = map[string]any{"codex_usage_updated_at": time.UnixMilli(due + 10000).Format(time.RFC3339)}
	require.False(t, waitingDegradationQuota(a, s, time.UnixMilli(due+12000)))
}

func TestDegradationRecoveryAndTerminalError(t *testing.T) {
	c := DefaultDegradationConfig()
	now := time.Now().UnixMilli()
	s := degradationState{}
	at := now
	for _, n := range []int64{3, 60, 180, 1440, 2880, 4320} {
		s.finish(c, degradationCheck{At: at, Result: "bad"})
		require.True(t, s.Blocked)
		require.Equal(t, now+n*dmMinute, s.next(c))
		at = s.next(c)
	}
	s.finish(c, degradationCheck{At: s.RecoveryAt, Result: "ok"})
	require.False(t, s.Blocked)
	require.Zero(t, s.Since)
	for _, blocked := range []bool{true, false} {
		s = degradationState{Blocked: blocked}
		s.finish(c, degradationCheck{At: now, Result: "error"})
		require.Equal(t, blocked, s.Blocked)
		s.plan(c, degradationStats{}, now+10*dmMinute-1, false)
		require.Empty(t, s.Pending)
		s.plan(c, degradationStats{}, now+10*dmMinute, false)
		require.Equal(t, "retry", s.Pending)
		s.finish(c, degradationCheck{At: now + 10*dmMinute, Result: "error"})
		s.plan(c, degradationStats{Group: true}, now+3*dmDay, false)
		require.True(t, s.Unavailable && s.Blocked)
		require.Empty(t, s.Pending)
		require.Zero(t, s.next(c))
	}
}

func TestDegradationRequestDedupAndScheduling(t *testing.T) {
	m := &DegradationMonitor{events: make(chan degradationSignal, 10)}
	cfg := DefaultDegradationConfig()
	cfg.Enabled = true
	m.snapshot.Store(&degradationSnapshot{Config: cfg, States: map[int64]degradationState{7: {Blocked: true, Unavailable: true}}})
	old := activeMonitor.Swap(m)
	defer activeMonitor.Store(old)
	a := &Account{ID: 7, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true}
	require.False(t, a.IsSchedulable())
	require.False(t, isPinnedCodexModelsAccountUsable(a))
	require.False(t, a.IsCredentialUsableForShadow())
	ctx, _ := newTestContext()
	group := int64(4)
	ctx.Set("api_key", &APIKey{GroupID: &group})
	e := OpsUpstreamErrorEvent{Platform: PlatformOpenAI, AccountID: 7, UpstreamStatusCode: 429, Message: "usage_limit_reached"}
	appendOpsUpstreamError(ctx, e)
	require.Empty(t, m.events)
	e.Message = "Rate limit exceeded"
	appendOpsUpstreamError(ctx, e)
	appendOpsUpstreamError(ctx, e)
	e.AccountID = 8
	e.UpstreamStatusCode = 529
	appendOpsUpstreamError(ctx, e)
	require.Len(t, m.events, 2)
	require.Equal(t, group, (<-m.events).Group)
	m.snapshot.Store(&degradationSnapshot{Config: DefaultDegradationConfig()})
	require.True(t, a.IsSchedulable())
	a.Schedulable = false
	require.False(t, a.IsSchedulable())
}

type monitorTestRepo struct {
	openAIAccountTestRepo
	pool []Account
}

func (r *monitorTestRepo) ListByPlatform(context.Context, string) ([]Account, error) {
	return r.pool, nil
}

func TestDegradationAlertRatio(t *testing.T) {
	repo := &monitorTestRepo{}
	v := &degradationSnapshot{Config: DefaultDegradationConfig(), States: map[int64]degradationState{}}
	v.Config.Enabled = true
	for id := int64(1); id <= 10; id++ {
		a := newCandyOAuthAccount()
		a.ID = id
		a.Schedulable = true
		a.Groups = []*Group{{ID: 1, Name: "test"}}
		repo.pool = append(repo.pool, *a)
	}
	m := &DegradationMonitor{accounts: repo}
	m.snapshot.Store(v)
	v.States[1] = degradationState{Waiting: true, Blocked: true}
	for i := 0; i <= 10; i++ {
		if i > 0 {
			v.States[int64(i)] = degradationState{Blocked: true, Since: 1}
		}
		board, err := m.Board(context.Background())
		require.NoError(t, err)
		if i < 2 {
			require.Empty(t, board.Alerts)
		} else {
			require.Len(t, board.Alerts, 1)
			require.Equal(t, i, board.Alerts[0].Blocked)
			require.Equal(t, i >= 5, board.Alerts[0].Critical)
		}
	}
	v.Config.AlertPercent = 80
	for id := int64(6); id <= 10; id++ {
		delete(v.States, id)
	}
	board, err := m.Board(context.Background())
	require.NoError(t, err)
	require.Len(t, board.Alerts, 1)
	require.True(t, board.Alerts[0].Critical)
	v.Config.Enabled = false
	b, err := m.Board(context.Background())
	require.NoError(t, err)
	require.Empty(t, b.Accounts)
}

// Optional local PostgreSQL integration. All objects live only on this connection.
func TestDegradationDatabaseLifecycle(t *testing.T) {
	dsn := os.Getenv("SUB2API_MONITOR_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	defer db.Close()
	_, err = db.Exec("CREATE TEMP TABLE accounts(id bigint primary key); INSERT INTO accounts VALUES (77); CREATE TEMP TABLE settings(key text primary key,value text,updated_at timestamptz); SET search_path TO pg_temp;")
	require.NoError(t, err)
	migration, err := os.ReadFile("../../migrations/254_account_degradation.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)

	ctx := context.Background()
	repo := &monitorTestRepo{}
	a := newCandyOAuthAccount()
	a.Status = StatusActive
	a.Schedulable = true
	repo.pool = []Account{*a}
	repo.accountsByID = map[int64]*Account{a.ID: a}
	up := &queuedHTTPUpstream{responses: []*http.Response{candySSEResponse("21", 100), candySSEResponse("29", 20), candySSEResponse("28", 21), candySSEResponse("20", 23), candySSEResponse("21", 250)}}
	m := &DegradationMonitor{accounts: repo, db: db, window: degradationwindow.NewTestWindow(t), test: &AccountTestService{accountRepo: repo, httpUpstream: up}, wake: make(chan struct{}, 1)}
	m.snapshot.Store(&degradationSnapshot{Config: DefaultDegradationConfig()})
	c := DefaultDegradationConfig()
	c.Enabled = true
	require.NoError(t, m.Configure(ctx, c))
	repo.pool[0].Schedulable = false
	a.Schedulable = false
	m.tick(ctx)
	m.workers.Wait()
	require.Empty(t, up.requests)
	board, err := m.Board(ctx)
	require.NoError(t, err)
	require.Empty(t, board.Accounts)
	require.ErrorIs(t, m.Action(ctx, a.ID, false), ErrDegradationAction)
	a.Schedulable = true
	repo.pool[0].Schedulable = true
	m.tick(ctx)
	m.workers.Wait()
	require.Len(t, up.requests, 1)
	body, err := io.ReadAll(up.requests[0].Body)
	require.NoError(t, err)
	require.Equal(t, degradationModel, gjson.GetBytes(body, "model").String())
	require.Equal(t, "medium", gjson.GetBytes(body, "reasoning.effort").String())
	now := time.Now().UnixMilli()
	require.NoError(t, m.change(ctx, func(tx *sql.Tx, v *degradationSnapshot) error {
		s := v.States[a.ID]
		s.Checked -= dmDay / 2
		s.Consumed = s.Checked
		return v.put(ctx, tx, a.ID, s)
	}))
	for i := 0; i < 5; i++ {
		require.NoError(t, m.window.Add(ctx, []degradationSignal{{At: now, Account: 77, Group: 1, Code: 429}}))
	}
	m.tick(ctx)
	m.tick(ctx)
	m.workers.Wait()
	require.Len(t, up.requests, 4)
	require.True(t, m.snapshot.Load().States[77].Blocked)
	m.snapshot.Store(&degradationSnapshot{})
	m.tick(ctx)
	require.True(t, m.snapshot.Load().States[77].Blocked)
	require.NoError(t, m.Action(ctx, 77, false))
	m.tick(ctx)
	m.workers.Wait()
	require.False(t, m.snapshot.Load().States[77].Blocked)
	require.Len(t, up.requests, 5)
	items, err := m.History(ctx, 77)
	require.NoError(t, err)
	require.Len(t, items, 3)
	require.Equal(t, "anomaly", items[1].Reason)
	require.Len(t, items[1].Runs, 3)
	require.Empty(t, items[1].Runs[0].Answer)
	require.Equal(t, "ok", items[0].Result)
	require.NoError(t, m.change(ctx, func(tx *sql.Tx, v *degradationSnapshot) error {
		return v.put(ctx, tx, 77, degradationState{Blocked: true, Unavailable: true})
	}))
	require.NoError(t, m.Action(ctx, 77, true))
	m.tick(ctx)
	m.workers.Wait()
	require.Len(t, up.requests, 5)
	require.False(t, m.snapshot.Load().States[77].Blocked)
	require.Equal(t, "released", m.snapshot.Load().States[77].Last.Result)
	c.Enabled = false
	require.NoError(t, m.Configure(ctx, c))
	require.ErrorIs(t, m.Action(ctx, 77, false), ErrDegradationAction)
}

func TestDegradationProbeShortCircuitAndFailures(t *testing.T) {
	c := DefaultDegradationConfig()
	c.Enabled = true
	a := newCandyOAuthAccount()
	a.Status = StatusActive
	a.Schedulable = true
	repo := &monitorTestRepo{}
	repo.accountsByID = map[int64]*Account{a.ID: a}
	up := &queuedHTTPUpstream{responses: []*http.Response{
		candySSEResponse("29", 10), candySSEResponse("21", 15),
		newJSONResponse(401, "unauthorized"), newJSONResponse(429, "too many requests"),
		candySSEResponse("", 0), newJSONResponse(429, "usage_limit_reached"),
	}}
	m := &DegradationMonitor{accounts: repo, test: &AccountTestService{accountRepo: repo, httpUpstream: up}}
	m.snapshot.Store(&degradationSnapshot{Config: c, States: map[int64]degradationState{a.ID: {Lease: "active"}}})
	check := func() degradationCheck {
		return m.probe(context.Background(), degradationJob{id: a.ID, lease: "active", cfg: c})
	}
	a.Schedulable = false
	require.Equal(t, "cancelled", check().Result)
	require.Empty(t, up.requests)
	a.Schedulable = true
	d := check()
	require.Equal(t, "ok", d.Result)
	require.Len(t, d.Runs, 2)
	require.Len(t, up.requests, 2)
	for _, msg := range []string{"401", "429", "upstream"} {
		d = check()
		require.Equal(t, "error", d.Result)
		require.Equal(t, msg, d.Error)
		require.Empty(t, d.Runs)
	}
	require.Zero(t, repo.setErrorID)
	require.Zero(t, repo.rateLimitedID)
	require.Equal(t, "quota", check().Result)
	require.Len(t, up.requests, 6)
}

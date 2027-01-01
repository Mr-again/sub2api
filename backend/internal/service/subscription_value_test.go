//go:build unit

package service

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionValueCoverage(t *testing.T) {
	require.True(t, valueModelMatch("gpt-6.3-astra-2026-12-11", "gpt-6.3-astra"))
	require.False(t, valueModelMatch("gpt-6.3-astra-preview", "gpt-6.3-astra"))
	c := defaultValueConfig()
	require.NoError(t, c.Validate())
	d := valueDay(time.Now(), c)
	var all []valueSample
	for i, m := range c.Models {
		for _, tier := range valueTiers {
			all = append(all, valueSample{Tier: tier, Date: d.AddDate(0, 0, -i%3).Format(time.DateOnly), Model: m.ID, Account: 1, Tokens: valueTokens{1000000}, Points: 5})
		}
	}
	r := buildValueReport(c, d, all)
	require.Equal(t, 8, r.Covered)
	require.Nil(t, r.Cells[2].Day)
	require.NotNil(t, r.Cells[2].Week)
	require.Equal(t, 6, buildValueReport(c, d.AddDate(0, 0, 1), all).Covered)
	c.SameDay = true
	require.Equal(t, 4, buildValueReport(c, d, all).Covered)
	c.Days = 1
	c.SameDay = false
	require.Equal(t, 4, buildValueReport(c, d, all).Covered)
	m := c.Models[0]
	m.Prices = [4]float64{1, 2, .1, 2}
	a := summarizeValue([]valueSample{{Tokens: valueTokens{2e6}, Points: 5}, {Tokens: valueTokens{0, 2e6}, Points: 7}, {Mock: true, Points: 7, Tokens: valueTokens{1e6}}}, m, 1)
	require.InDelta(t, 6./12*100*30/7, a.Monthly, .00001)
	require.Equal(t, 2, a.Count)
	c.DailyLimit = 10
	c.WeeklyLimit = 60
	require.NotEmpty(t, valueBudget(c, 6, 40))
	require.NotEmpty(t, valueBudget(c, 0, 55))
	require.Empty(t, valueBudget(c, 3, 53))
	a1 := ValueAccount{ID: 2, Tier: "plus"}
	require.True(t, valueAllowed(c, "plus", a1))
	require.False(t, valueAllowed(c, "pro", a1))
	c.Plus = []int64{3}
	require.False(t, valueAllowed(c, "plus", a1))
}

func TestSubscriptionValueWindow(t *testing.T) {
	for _, mode := range []string{"clean", "mixed", "reset", "gap", "duplicate", "probe", "empty", "backward"} {
		var st valueStream
		ts := time.Now()
		feed := func(kind int, pct float64, model, rid string) *valueSample {
			ts = ts.Add(time.Minute)
			return st.push(valueEvent{id: 2, tier: "plus", ts: ts, kind: kind, pct: pct, reset: 1 << 34, model: model, rid: rid, tokens: valueTokens{1, 2, 3, 4}})
		}
		feed(2, 1, "", "")
		feed(2, 2, "", "")
		feed(1, 0, "a", "1")
		feed(2, 3, "", "")
		switch mode {
		case "mixed":
			feed(1, 0, "b", "2")
		case "reset":
			feed(2, 0, "", "")
		case "gap":
			ts = ts.Add(7 * time.Hour)
		case "duplicate":
			feed(1, 0, "a", "1")
		case "probe":
			feed(0, 0, "", "")
		case "empty":
			feed(2, 4, "", "")
		case "backward":
			feed(2, 2, "", "")
		}
		feed(1, 0, "a", "3")
		s := feed(2, 7, "", "")
		if mode == "clean" {
			require.NotNil(t, s)
			require.Equal(t, valueTokens{2, 4, 6, 8}, s.Tokens)
		} else {
			require.Nil(t, s, mode)
		}
	}
}

const valueSSE = `data: {"type":"response.completed","response":{"model":"gpt-6-luna","status":"completed","usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":700},"output_tokens":30},"output":[{"type":"message","content":[{"type":"output_text","text":"patch"}]}]}}
`

type fixtureQuota struct {
	n     int
	reset int64
}

func (f *fixtureQuota) QueryUsage(context.Context, int64) (*OpenAIQuotaUsage, error) {
	f.n++
	return &OpenAIQuotaUsage{PlanType: "plus", RateLimit: &OpenAIRateLimit{Allowed: true, PrimaryWindow: &OpenAIRateLimitWindow{LimitWindowSeconds: 604800, UsedPercent: []float64{0, 0, 0, 1, 6, 6}[min(f.n, 5)], ResetAt: f.reset}}}, nil
}

func TestSubscriptionValuePostgres(t *testing.T) {
	dsn := os.Getenv("VALUE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an empty disposable PostgreSQL database")
	}
	db, e := sql.Open("postgres", dsn)
	require.NoError(t, e)
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(q string, args ...any) { _, e := db.Exec(q, args...); require.NoError(t, e) }
	exec("CREATE SCHEMA quota")
	defer db.Exec("DROP SCHEMA quota CASCADE")
	exec(`CREATE TEMP TABLE accounts(id bigint PRIMARY KEY,name text,platform text,type text,quota_dimension text,created_at timestamptz,deleted_at timestamptz,credentials jsonb);
 CREATE TEMP TABLE usage_logs(account_id bigint,created_at timestamptz,request_id text,model text,upstream_model text,service_tier text,billing_mode text,long_context_billing_applied boolean default false,input_tokens int,output_tokens int,cache_read_tokens int,cache_creation_tokens int);
 CREATE TEMP TABLE codex_quota_observations(account_id bigint,observed_at timestamptz,used_pct float8,resets_at timestamptz,source text,request_id text,recorded_at timestamptz default now());`)
	for _, name := range []string{"257_weekly_quota", "260_subscription_value", "260_subscription_value"} {
		b, e := os.ReadFile("../../migrations/" + name + ".sql")
		require.NoError(t, e)
		exec(string(b))
	}
	exec(`INSERT INTO accounts VALUES(1,'test','openai','oauth','global',now(),NULL,'{"plan_type":"plus"}'),(2,'pro','openai','oauth','global',now(),NULL,'{"plan_type":"pro200"}');
 INSERT INTO quota.tier_events(account_id,effective_at,tier,source) VALUES(2,now()-interval '5 days','pro','manual')`)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	cache := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer cache.Close()
	v := &SubscriptionValue{db: db, cache: cache, wake: make(chan struct{}, 1)}
	require.True(t, v.reserve(ctx, 1, "owner"))
	v.release(ValueLeaseKey(1), "wrong")
	require.False(t, v.reserve(ctx, 1, "other"))
	v.release(ValueLeaseKey(1), "owner")
	mr.ZAdd("concurrency:account:1", 1, "request")
	require.False(t, v.reserve(ctx, 1, "owner"))
	mr.Del("concurrency:account:1")
	c, e := v.Config(ctx)
	require.NoError(t, e)
	c.Pro = []int64{2}
	require.NoError(t, v.Save(ctx, c))
	require.ErrorIs(t, v.Save(ctx, c), ErrValueConflict)
	c, e = v.Config(ctx)
	require.NoError(t, e)
	require.Equal(t, []int64{2}, c.Pro)
	day := valueDay(time.Now(), c).AddDate(0, 0, -1)
	exec(`INSERT INTO codex_quota_observations(account_id,observed_at,used_pct,resets_at,source,request_id) SELECT 2,$1::timestamptz+i*interval '10 minutes',case i when 1 then 1 when 2 then 2 else 7 end,now()+interval '2 days','header',i::text FROM generate_series(1,3) i`, day)
	exec(`INSERT INTO usage_logs(account_id,created_at,request_id,model,upstream_model,input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens) VALUES(2,$1,'3','alias','gpt-6.1-terra',100,20,300,0)`, day.Add(31*time.Minute))
	r, e := v.Report(ctx, c, day)
	require.NoError(t, e)
	require.Equal(t, 1, r.Covered)
	require.Equal(t, 5., r.Cells[7].Day.Points)
	_, _, e = valueResponse(strings.NewReader(valueSSE), "unexpected")
	require.Error(t, e)
	a := &Account{ID: 1, Name: "fixture", Type: AccountTypeOAuth, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 2, Credentials: map[string]any{"access_token": "test", "plan_type": "plus"}}
	up := &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(200, valueSSE), newJSONResponse(200, valueSSE)}}
	v.test = &AccountTestService{accountRepo: &mockAccountRepoForGemini{accountsByID: map[int64]*Account{1: a}}, httpUpstream: up}
	v.quota = &fixtureQuota{reset: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, v.Action(ctx, true))
	require.NoError(t, v.tick(ctx))
	board, e := v.Board(ctx)
	require.NoError(t, e)
	require.Equal(t, "已完成", board["status"])
	require.False(t, mr.Exists(ValueLeaseKey(1)))
	require.Len(t, up.requests, 2)
	r, e = v.Report(ctx, c, valueDay(time.Now(), c))
	require.NoError(t, e)
	require.NotNil(t, r.Cells[0].Day)
	require.True(t, r.Cells[0].Day.Mock)
	require.Equal(t, valueTokens{300, 30, 700, 0}, r.Cells[0].Day.Tokens)
	require.NoError(t, v.Action(ctx, false))
	require.NoError(t, v.tick(ctx))
}

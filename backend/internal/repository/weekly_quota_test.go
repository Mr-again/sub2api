//go:build unit

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// Run only against an empty, disposable database. Everything rolls back.
func TestWeeklyQuotaPostgres(t *testing.T) {
	dsn := os.Getenv("WEEKLY_QUOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEEKLY_QUOTA_TEST_DSN to an empty database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	exec := func(s string) {
		t.Helper()
		_, e := tx.Exec(s)
		require.NoError(t, e)
	}
	exec(`CREATE SCHEMA quota;
    CREATE TEMP TABLE accounts (id bigint primary key, name text, created_at timestamptz default now(),
        platform text default 'openai',type text default 'oauth',quota_dimension text default 'global',credentials jsonb);
    CREATE TEMP TABLE users (id bigint primary key,username text,email text);
    INSERT INTO accounts(id,name,credentials) VALUES(1,'account','{"plan_type":"chatgpt_pro"}');
    INSERT INTO users VALUES(1,'Alice','x'),(2,'Alice','y');`)
	migration, err := os.ReadFile("../../migrations/257_weekly_quota.sql")
	require.NoError(t, err)
	exec(string(migration))
	exec(string(migration))
	modelCosts, err := os.ReadFile("../../migrations/258_weekly_model_estimates.sql")
	require.NoError(t, err)
	exec(string(modelCosts))
	exec(`UPDATE accounts SET credentials='{"plan_type":"pro"}' WHERE id=1;
    UPDATE accounts SET credentials='{"plan_type":"pro-max"}' WHERE id=1;
    INSERT INTO accounts(id,name,credentials) VALUES(2,'two','{"plan_type":"pro_lite"}'),
        (3,'three','{"plan_type":"Plus"}'),(4,'four','{"plan_type":"future_sku"}');
    INSERT INTO accounts(id,type) VALUES (5,'apikey');`)
	var plans string
	require.NoError(t, tx.QueryRow("SELECT string_agg(tier,',' ORDER BY id) FROM quota.tiers").Scan(&plans))
	require.Equal(t, "pro,promax,prolite,plus,futuresku", plans)
	exec(`INSERT INTO quota.runs(starts,ends,event_id,reason,factors) VALUES('2026-12-01','2026-12-20',1,'refresh','[]');
    INSERT INTO quota.hourly(run_id,bucket,account_id,user_id,tier,model,basis,inferred,requests,native,equivalent) VALUES
      (1,'2026-12-12 16:00Z',1,1,'pro','a','observed',false,1,.4,.4),
      (1,'2026-12-13 03:00Z',3,1,'plus','a','shared',false,1,2,.1),
      (1,'2026-12-18 03:00Z',3,1,'plus','a','observed',false,1,1.6,.1),
      (1,'2026-12-18 03:00Z',4,2,'futuresku','a','observed',false,2,.2,NULL),
      (1,'2026-12-18 03:00Z',4,2,'futuresku','a','pending',false,1,NULL,NULL),
      (1,'2026-12-18 03:00Z',4,NULL,'futuresku','','unassigned',false,0,.5,NULL),
      (1,'2026-12-19 16:00Z',1,1,'pro','a','observed',false,1,9,9);
    INSERT INTO quota.hourly(run_id,bucket,account_id,user_id,tier,model,basis,inferred,requests,native,equivalent)
      SELECT 1,'2026-12-18 03:00Z',1,i,'pro','a','observed',false,1,.01,.01 FROM generate_series(3,16)i;
    UPDATE quota.hourly SET superseded_by=1 WHERE user_id=16;`)
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	start := time.Date(2026, 12, 13, 0, 0, 0, 0, loc)
	repo := &usageLogRepository{sql: tx}
	for _, grain := range []string{"day", "hour"} {
		raw, err := repo.WeeklyQuota(context.Background(), start, start.AddDate(0, 0, 7), grain, 1)
		require.NoError(t, err)
		var result struct {
			Summary struct {
				Requests, Pending, Unconverted int
				Equivalent                     float64
			}
			Ranking []struct {
				Name       string
				Equivalent *float64
				Tiers      map[string]float64
			}
			Details []struct{ Account string }
			Top     []struct {
				UserID int64 `json:"user_id"`
			}
			Trend []struct {
				Date       string
				Equivalent float64
			}
		}
		require.NoError(t, json.Unmarshal(raw, &result))
		require.Equal(t, 19, result.Summary.Requests)
		require.Equal(t, 1, result.Summary.Pending)
		require.Equal(t, 2, result.Summary.Unconverted)
		require.InDelta(t, .73, result.Summary.Equivalent, 1e-10)
		require.Len(t, result.Ranking, 15)
		require.Equal(t, "Alice", result.Ranking[0].Name)
		require.InDelta(t, .6, *result.Ranking[0].Equivalent, 1e-10)
		require.InDelta(t, 3.6, result.Ranking[0].Tiers["plus"], 1e-10)
		require.Nil(t, result.Ranking[14].Equivalent)
		require.NotEmpty(t, result.Details)
		for _, d := range result.Details {
			require.NotEqual(t, "four", d.Account)
		}
		ids := map[int64]bool{}
		for _, p := range result.Top {
			ids[p.UserID] = true
		}
		require.Len(t, ids, 12)
		require.Contains(t, result.Trend[0].Date, "2026-12-13")
		var sum float64
		for _, p := range result.Trend {
			sum += p.Equivalent
		}
		require.InDelta(t, .6, sum, 1e-10)
	}
}

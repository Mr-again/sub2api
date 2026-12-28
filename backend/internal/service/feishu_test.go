package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type feishuAccountList struct {
	AccountRepository
	rows []Account
}

func (f feishuAccountList) ListAllWithFilters(_ context.Context, platform, kind, status, search string, group int64, privacy string) ([]Account, error) {
	if platform != "openai" || kind != "oauth" || status != "" || group != 0 {
		panic("incorrect pool scope")
	}
	return f.rows, nil
}
func TestFeishuPool(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	a := Account{ID: 1, Platform: "openai", Type: "oauth", Status: "active", Schedulable: true, Credentials: map[string]any{"plan_type": "plus"}, Extra: map[string]any{"codex_usage_updated_at": now, "codex_5h_used_percent": 20, "codex_7d_used_percent": 75}}
	blocked := a
	blocked.ID = 2
	blocked.Status = "error"
	blocked.Credentials = map[string]any{"plan_type": "pro_200"}
	off := a
	off.Schedulable = false
	shadow := a
	shadow.ParentAccountID = &a.ID
	s := FeishuService{accounts: feishuAccountList{rows: []Account{a, blocked, off, shadow}}}
	c := defaultFeishu()
	c.Weights["pro"] = 8
	r, err := s.Report(context.Background(), c)
	require.NoError(t, err)
	require.Equal(t, 2, r.Accounts)
	require.Equal(t, 1, r.Blocked)
	require.Equal(t, 9.0, r.Total)
	require.InDelta(t, 0.8, r.Five.Available, 0.00001)
	require.Equal(t, 0.25, r.Week.Available)
	require.Equal(t, 1, r.Week.Missing)
	require.Equal(t, 0.75, r.Week.Used)
}
func TestFeishuMissingData(t *testing.T) {
	var w OpenAIRateLimitWindow
	require.NoError(t, json.Unmarshal([]byte(`{"used_percent":0,"limit_window_seconds":18000}`), &w))
	require.False(t, w.missingUsage)
	require.Equal(t, int64(18000), w.LimitWindowSeconds)
	require.NoError(t, json.Unmarshal([]byte(`{"used_percent":null}`), &w))
	require.True(t, w.missingUsage)
	now := time.Now()
	a := Account{Extra: map[string]any{"codex_usage_updated_at": now.Add(-time.Hour).Format(time.RFC3339), "codex_5h_used_percent": 5}}
	require.Negative(t, cachedFeishuPercent(&a, "5h", now))
	a.Extra["codex_usage_updated_at"] = now.Format(time.RFC3339)
	a.Extra["codex_5h_reset_at"] = now.Add(-time.Minute).Format(time.RFC3339)
	require.Negative(t, cachedFeishuPercent(&a, "5h", now))
}
func TestFeishuNotificationCycle(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	c := defaultFeishu()
	c.Enabled = true
	c.Alert = true
	c.Webhook = "https://open.feishu.cn/open-apis/bot/v2/hook/abcd1234"
	c.Secret = "test-only"
	c.Clock = "00:00"
	c.Zone = "UTC"
	cfg, _ := json.Marshal(c)
	repo := feishuAccountList{}
	svc := FeishuService{db: db, accounts: repo}
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	var titles []string
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Sign, Timestamp string
			Card            struct {
				Header struct{ Title struct{ Content string } }
			}
		}
		require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
		mac := hmac.New(sha256.New, []byte(payload.Timestamp+"\n"+c.Secret))
		require.Equal(t, base64.StdEncoding.EncodeToString(mac.Sum(nil)), payload.Sign)
		titles = append(titles, payload.Card.Header.Title.Content)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0}`))}, nil
	})
	date := time.Now().UTC().Format("2006-01-02")
	run := func(st feishuState) {
		state, _ := json.Marshal(st)
		rows := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"config", "state"}).AddRow(cfg, state) }
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT pg_try").WillReturnRows(sqlmock.NewRows([]string{"leader"}).AddRow(true))
		mock.ExpectQuery("SELECT config,state").WillReturnRows(rows())
		mock.ExpectQuery("SELECT config,state.*FOR UPDATE").WillReturnRows(rows())
		mock.ExpectExec("UPDATE feishu_notifications").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		require.NoError(t, svc.run(context.Background()))
	}
	run(feishuState{})
	require.Equal(t, []string{"额度日报", "建议扩容 · 7d 可用额度不足"}, titles)
	run(feishuState{Date: date, Low: true})
	require.Len(t, titles, 2)
	repo.rows = []Account{{Schedulable: true, Status: "active", Credentials: map[string]any{"plan_type": "plus"}, Extra: map[string]any{"codex_usage_updated_at": time.Now().UTC().Format(time.RFC3339), "codex_5h_used_percent": 20, "codex_7d_used_percent": 80}}}
	svc.accounts = repo
	run(feishuState{Date: date, Low: true})
	require.Equal(t, "额度已恢复 · 7d", titles[2])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFeishuValidation(t *testing.T) {
	c := defaultFeishu()
	require.NoError(t, c.Validate())
	c.Enabled = true
	require.Error(t, c.Validate())
	c.Webhook = "https://open.feishu.cn/open-apis/bot/v2/hook/01234567"
	require.NoError(t, c.Validate())
	c.Webhook += "?redirect=1"
	require.Error(t, c.Validate())
}

func TestFeishuReportText(t *testing.T) {
	r := FeishuReport{Accounts: 28, Total: 161, Tiers: map[string]int{"pro": 7, "plus": 21}, Five: FeishuWindow{Available: 7.77}, Week: FeishuWindow{Available: 22.88}}
	require.Equal(t, "OpenAI / OAuth\n开启调度 28 个：plus × 21 · pro × 7\n已折算总额度 161.00 单位\n5 小时：可用 7.77（4.8%）\n7 天：可用 22.88（14.2%）", r.Text())
}

type versionSource struct {
	GitHubReleaseClient
	tag   string
	ahead int
}

func (v versionSource) FetchLatestRelease(context.Context, string) (*GitHubRelease, error) {
	return &GitHubRelease{TagName: v.tag}, nil
}
func (v versionSource) DeploymentAhead(context.Context, string) (int, error) { return v.ahead, nil }

func TestFeishuVersions(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	svc := FeishuService{db: db, build: BuildInfo{Version: "0.2.33", Commit: strings.Repeat("a", 40)}}
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	require.NoError(t, svc.checkVersions(context.Background(), now.Add(-time.Minute)))
	require.NoError(t, svc.checkVersions(context.Background(), now.Add(time.Hour)))
	c := defaultFeishu()
	c.Enabled = true
	c.Daily = false
	c.Webhook = "https://open.feishu.cn/open-apis/bot/v2/hook/abcd1234"
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	sent := 0
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		sent++
		b, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Contains(t, string(b), "0.2.34")
		require.Contains(t, string(b), "落后 3 个提交")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0}`))}, nil
	})
	run := func(date, want, status string) {
		cfg, _ := json.Marshal(c)
		state, _ := json.Marshal(feishuState{VersionDate: date})
		rows := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"config", "state"}).AddRow(cfg, state) }
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT pg_try").WillReturnRows(sqlmock.NewRows([]string{"leader"}).AddRow(true))
		mock.ExpectQuery("SELECT config,state").WillReturnRows(rows())
		if status == "" {
			mock.ExpectRollback()
		} else {
			mock.ExpectQuery("SELECT config,state.*FOR UPDATE").WillReturnRows(rows())
			mock.ExpectExec("UPDATE feishu_notifications").WithArgs(want, "2026-12-29 09:00 北京时间 · "+status).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		}
		require.NoError(t, svc.checkVersions(context.Background(), now))
		require.NoError(t, mock.ExpectationsWereMet())
	}
	const today = "2026-12-29"
	run("", "", "")
	c.VersionNotify = true
	svc.github = versionSource{tag: "v0.2.33"}
	run("", today, "已是最新版本")
	svc.github = versionSource{tag: "invalid"}
	run("", "", "上游正式版检查失败")
	svc.github = versionSource{tag: "v0.2.34", ahead: 3}
	run("", today, "升级提醒已送达")
	run(today, "", "")
	require.Equal(t, 1, sent)
}

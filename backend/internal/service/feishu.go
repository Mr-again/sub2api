package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

type FeishuConfig struct {
	VersionNotify bool
	Enabled       bool
	OpenAIOAuth   bool
	Webhook       string
	Secret        string
	Daily         bool
	Clock         string
	Zone          string
	Alert         bool
	Window        string
	Low           float64
	Recovery      float64
	Interval      int
	Weights       map[string]float64
}

type feishuState struct {
	VersionDate    string
	VersionStatus  string
	MissingWeights bool
	Date           string
	Low            bool
	Checked        time.Time
	Delivery       string
}
type FeishuSettings struct {
	VersionStatus string
	Config        FeishuConfig
	HasWebhook    bool
	HasSecret     bool
	Delivery      string
}
type FeishuService struct {
	github   GitHubReleaseClient
	build    BuildInfo
	db       *sql.DB
	accounts AccountRepository
	quota    *OpenAIQuotaService
}

func (s *AccountTestService) Feishu() *FeishuService { return s.feishu }

func defaultFeishu() FeishuConfig {
	return FeishuConfig{OpenAIOAuth: true, Daily: true, Clock: "22:05", Zone: "Asia/Shanghai", Window: "7d", Low: 10, Recovery: 15, Interval: 5, Weights: map[string]float64{"plus": 1}}
}

var feishuHook = regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[A-Za-z0-9_-]{8,128}$`)
var feishuTier = regexp.MustCompile(`^[a-z0-9]{1,80}$`)

func (c FeishuConfig) Validate() error {
	if c.Webhook != "" && !feishuHook.MatchString(c.Webhook) || c.Enabled && c.Webhook == "" {
		return errors.New("请填写飞书群机器人的 HTTPS Webhook")
	}
	if c.Enabled && !c.OpenAIOAuth && (c.Daily || c.Alert || !c.VersionNotify) {
		return errors.New("请选择监控的平台和类型")
	}
	if _, err := time.Parse("15:04", c.Clock); err != nil || len(c.Clock) != 5 {
		return errors.New("日报时间格式应为 HH:mm")
	}
	if _, err := time.LoadLocation(c.Zone); err != nil || c.Zone == "" {
		return errors.New("无效时区")
	}
	if c.Window != "5h" && c.Window != "7d" || !(0 < c.Low && c.Low < c.Recovery && c.Recovery <= 100) || c.Interval < 1 || c.Interval > 1440 {
		return errors.New("请检查告警窗口、阈值和检查间隔")
	}
	if len(c.Secret) > 256 || len(c.Weights) > 200 || c.OpenAIOAuth && len(c.Weights) == 0 {
		return errors.New("请检查签名密钥和档位配置")
	}
	for k, w := range c.Weights {
		if !feishuTier.MatchString(k) || !(w > 0 && w <= 1000000) {
			return errors.New("每档额度必须是正数，档位名称使用小写字母和数字")
		}
	}
	return nil
}

type feishuReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readFeishu(ctx context.Context, db feishuReader, lock bool) (FeishuConfig, feishuState, error) {
	q := "SELECT config,state FROM feishu_notifications WHERE id=1"
	if lock {
		q += " FOR UPDATE"
	}
	var cfg, st []byte
	c := defaultFeishu()
	var state feishuState
	if err := db.QueryRowContext(ctx, q).Scan(&cfg, &st); err != nil {
		return c, state, err
	}
	// Replace, rather than merge, the configured weights when decoding JSON.
	if string(cfg) != "{}" {
		c.Weights = nil
	}
	if err := json.Unmarshal(cfg, &c); err != nil {
		return c, state, err
	}
	err := json.Unmarshal(st, &state)
	return c, state, err
}
func (s *FeishuService) Settings(ctx context.Context) (FeishuSettings, error) {
	c, state, err := readFeishu(ctx, s.db, false)
	out := FeishuSettings{Config: c, HasSecret: c.Secret != "", HasWebhook: c.Webhook != "", Delivery: state.Delivery, VersionStatus: state.VersionStatus}
	out.Config.Webhook = ""
	out.Config.Secret = ""
	return out, err
}
func (s *FeishuService) Save(ctx context.Context, c FeishuConfig, clearSecret bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, state, err := readFeishu(ctx, tx, true)
	if err != nil {
		return err
	}
	if c.Webhook == "" {
		c.Webhook = old.Webhook
	}
	if clearSecret {
		c.Secret = ""
	} else if c.Secret == "" {
		c.Secret = old.Secret
	}
	if err = c.Validate(); err != nil {
		return err
	}
	if c.Window != old.Window || c.Alert != old.Alert || c.Enabled != old.Enabled || c.Webhook != old.Webhook {
		state.Low = false
	}
	state.Checked = time.Time{}
	cfg, _ := json.Marshal(c)
	st, _ := json.Marshal(state)
	if _, err = tx.ExecContext(ctx, "UPDATE feishu_notifications SET config=$1,state=$2 WHERE id=1", string(cfg), string(st)); err != nil {
		return err
	}
	return tx.Commit()
}
func feishuPlan(s string) string {
	k := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(s)))
	switch k {
	case "chatgptpro", "pro200":
		return "pro"
	case "pro100":
		return "prolite"
	case "pro500":
		return "promax"
	case "":
		return "unknown"
	}
	return k
}

type FeishuWindow struct {
	Available, Used float64
	Missing         int
}
type FeishuReport struct {
	Accounts, Blocked, Unweighted int
	Total                         float64
	Tiers                         map[string]int
	Five, Week                    FeishuWindow
}

func (w *FeishuWindow) add(weight, p float64) {
	if p < 0 || math.IsNaN(p) || math.IsInf(p, 0) {
		w.Missing++
		return
	}
	used := weight * min(p, 100) / 100
	w.Used += used
	w.Available += weight - used
}
func cachedFeishuPercent(a *Account, key string, now time.Time) float64 {
	observed, err := parseTime(a.GetExtraString("codex_usage_updated_at"))
	if err != nil || observed.After(now) || now.Sub(observed) > 5*time.Minute {
		return -1
	}
	p, err := strconv.ParseFloat(fmt.Sprint(a.Extra["codex_"+key+"_used_percent"]), 64)
	if err != nil || math.IsNaN(p) || math.IsInf(p, 0) || p < 0 {
		return -1
	}
	win := buildCodexUsageProgressFromExtra(a.Extra, key, now)
	if win == nil || win.ResetsAt != nil && !win.ResetsAt.After(now) {
		return -1
	}
	return p
}
func (s *FeishuService) observe(ctx context.Context, a *Account) (float64, float64) {
	now := time.Now()
	five, week := cachedFeishuPercent(a, "5h", now), cachedFeishuPercent(a, "7d", now)
	if five >= 0 && week >= 0 {
		return five, week
	}
	u, err := s.quota.QueryUsage(ctx, a.ID)
	if err != nil || u == nil || u.RateLimit == nil {
		return -1, -1
	}
	five, week = -1, -1
	for _, w := range []*OpenAIRateLimitWindow{u.RateLimit.PrimaryWindow, u.RateLimit.SecondaryWindow} {
		if w == nil || w.missingUsage || w.ResetAt > 0 && w.ResetAt <= time.Now().Unix() {
			continue
		}
		switch w.LimitWindowSeconds {
		case 18000:
			five = w.UsedPercent
		case 604800:
			week = w.UsedPercent
		}
	}
	return five, week
}
func (s *FeishuService) Report(ctx context.Context, c FeishuConfig) (FeishuReport, error) {
	r := FeishuReport{Tiers: map[string]int{}}
	if !c.OpenAIOAuth {
		return r, nil
	}
	list, err := s.accounts.ListAllWithFilters(ctx, PlatformOpenAI, AccountTypeOAuth, "", "", 0, "")
	if err != nil {
		return r, err
	}
	var mu sync.Mutex
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(4)
	for i := range list {
		a := &list[i]
		if !a.Schedulable || a.IsShadow() || a.IsSyntheticUITest() {
			continue
		}
		g.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			tier := feishuPlan(a.GetCredential("plan_type"))
			weight := c.Weights[tier]
			blocked := !a.IsSchedulable()
			five, week := -1.0, -1.0
			if !blocked && weight > 0 {
				five, week = s.observe(ctx, a)
			}
			mu.Lock()
			defer mu.Unlock()
			r.Accounts++
			r.Tiers[tier]++
			if blocked {
				r.Blocked++
			}
			if weight <= 0 {
				r.Unweighted++
				return nil
			}
			r.Total += weight
			r.Five.add(weight, five)
			r.Week.add(weight, week)
			return nil
		})
	}
	err = g.Wait()
	return r, err
}
func (r FeishuReport) Text() string {
	var tiers []string
	for k, n := range r.Tiers {
		tiers = append(tiers, fmt.Sprintf("%s × %d", k, n))
	}
	sort.Strings(tiers)
	accounts := fmt.Sprintf("开启调度 %d 个", r.Accounts)
	if len(tiers) > 0 {
		accounts += "：" + strings.Join(tiers, " · ")
	}
	lines := []string{"OpenAI / OAuth", accounts, fmt.Sprintf("已折算总额度 %.2f 单位", r.Total)}
	for _, v := range []struct {
		name string
		w    FeishuWindow
	}{{"5 小时", r.Five}, {"7 天", r.Week}} {
		pct := "—"
		if r.Total > 0 {
			pct = fmt.Sprintf("%.1f%%", 100*v.w.Available/r.Total)
		}
		lines = append(lines, fmt.Sprintf("%s：可用 %.2f（%s）", v.name, v.w.Available, pct))
	}
	return strings.Join(lines, "\n")
}
func feishuSend(ctx context.Context, c FeishuConfig, title, body, color string) error {
	if !feishuHook.MatchString(c.Webhook) {
		return errors.New("请先保存飞书 Webhook")
	}
	payload := map[string]any{"msg_type": "interactive", "card": map[string]any{"header": map[string]any{"template": color, "title": map[string]string{"tag": "plain_text", "content": title}}, "elements": []any{map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": body}}}}}
	if c.Secret != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(ts+"\n"+c.Secret))
		payload["timestamp"] = ts
		payload["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", c.Webhook, bytes.NewReader(b))
	if err != nil {
		return errors.New("飞书地址无效")
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("飞书连接失败")
	}
	defer resp.Body.Close()
	var ack struct {
		Code *int `json:"code"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&ack) != nil || ack.Code == nil {
		return fmt.Errorf("飞书响应异常（HTTP %d）", resp.StatusCode)
	}
	if *ack.Code != 0 {
		return fmt.Errorf("飞书拒绝投递，错误码 %d", *ack.Code)
	}
	return nil
}
func (s *FeishuService) Preview(ctx context.Context) (string, error) {
	c, _, err := readFeishu(ctx, s.db, false)
	if err != nil {
		return "", err
	}
	r, err := s.Report(ctx, c)
	return r.Text(), err
}
func (s *FeishuService) Test(ctx context.Context) error {
	c, _, err := readFeishu(ctx, s.db, false)
	if err != nil {
		return err
	}
	err = feishuSend(ctx, c, "飞书通知 · 测试", "中转站飞书通知连接成功。", "blue")
	result := time.Now().Format(time.RFC3339) + " 测试卡片 "
	if err != nil {
		result += err.Error()
	} else {
		result += "已送达"
	}
	_, dbErr := s.db.ExecContext(ctx, "UPDATE feishu_notifications SET state=jsonb_set(state,'{Delivery}',to_jsonb($1::text)) WHERE id=1", result)
	if dbErr != nil && err == nil {
		return errors.New("投递成功，记录结果失败")
	}
	return err
}

func (s *FeishuService) tick() {
	if err := s.checkVersions(context.Background(), time.Now()); err != nil {
		slog.Warn("feishu version check failed", "error", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if err := s.run(ctx); err != nil {
		slog.Warn("feishu monitor check failed", "error", err)
	}
}
func (s *FeishuService) run(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var leader bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(4196202601)").Scan(&leader); err != nil || !leader {
		return err
	}
	c, st, err := readFeishu(ctx, tx, false)
	if err != nil || !c.Enabled {
		return err
	}
	loc, err := time.LoadLocation(c.Zone)
	if err != nil {
		return err
	}
	now := time.Now().In(loc)
	date := now.Format("2006-01-02")
	daily := c.Daily && date != st.Date && now.Format("15:04") >= c.Clock
	check := c.Alert && now.Sub(st.Checked) >= time.Duration(c.Interval)*time.Minute
	if !daily && !check {
		return nil
	}
	r, err := s.Report(ctx, c)
	if err != nil {
		return err
	}
	// Recheck configuration under the row lock before sending to the destination.
	current, latest, err := readFeishu(ctx, tx, true)
	st.Delivery = latest.Delivery
	if err != nil {
		return err
	}
	before, _ := json.Marshal(c)
	after, _ := json.Marshal(current)
	if !bytes.Equal(before, after) {
		return nil
	}
	var results []string
	send := func(title, color string) bool {
		err := feishuSend(ctx, c, title, r.Text(), color)
		result := title + " 已送达"
		if err != nil {
			result = title + " " + err.Error()
		}
		results = append(results, result)
		return err == nil
	}
	if daily && send("额度日报", "blue") {
		st.Date = date
	}
	if check {
		w := r.Week
		if c.Window == "5h" {
			w = r.Five
		}
		pct := 0.0
		if r.Total > 0 {
			pct = w.Available / r.Total * 100
		}
		// Unknown tier weights make the full-pool denominator indeterminate.
		if r.Unweighted > 0 && !st.MissingWeights {
			st.MissingWeights = send("额度告警待配置 · 请补齐档位比例", "orange")
		}
		if r.Unweighted == 0 {
			st.MissingWeights = false
			if !st.Low && pct < c.Low {
				if send("建议扩容 · "+c.Window+" 可用额度不足", "red") {
					st.Low = true
				}
			}
			if st.Low && pct >= c.Recovery {
				if send("额度已恢复 · "+c.Window, "green") {
					st.Low = false
				}
			}
		}
		st.Checked = now
	}
	if len(results) > 0 {
		st.Delivery = now.Format(time.RFC3339) + " " + strings.Join(results, "；")
	}
	b, _ := json.Marshal(st)
	if _, err = tx.ExecContext(ctx, "UPDATE feishu_notifications SET state=$1 WHERE id=1", string(b)); err != nil {
		return err
	}
	return tx.Commit()
}

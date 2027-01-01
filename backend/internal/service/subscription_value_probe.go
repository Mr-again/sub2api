package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type valueProbe struct {
	v           *SubscriptionValue
	id          int64
	a           *Account
	model       ValueModel
	c           ValueConfig
	tier, token string
	begin       *OpenAIRateLimitWindow
	sample      valueSample
	spent       float64
	sent        int
	uncertain   bool
}

func (v *SubscriptionValue) read(ctx context.Context, id int64, tier string) (*OpenAIRateLimitWindow, error) {
	u, e := v.quota.QueryUsage(ctx, id)
	if e != nil {
		return nil, e
	}
	if u == nil || u.RateLimit == nil || !u.RateLimit.Allowed || u.RateLimit.LimitReached || u.PlanType != "" && feishuPlan(u.PlanType) != tier {
		return nil, errors.New("账号档位或额度异常")
	}
	var week *OpenAIRateLimitWindow
	for _, w := range []*OpenAIRateLimitWindow{u.RateLimit.PrimaryWindow, u.RateLimit.SecondaryWindow} {
		if w == nil || w.missingUsage {
			continue
		}
		if w.LimitWindowSeconds == 18000 && w.UsedPercent >= 95 {
			return nil, errors.New("短窗余量不足")
		}
		if w.LimitWindowSeconds == 604800 && w.UsedPercent >= 0 && w.UsedPercent <= 100 {
			week = w
		}
	}
	if week == nil {
		return nil, errors.New("缺少周额度")
	}
	return week, nil
}

func valueResponse(body io.Reader, model string) (valueTokens, string, error) {
	scan := bufio.NewScanner(io.LimitReader(body, 16<<20))
	scan.Buffer(make([]byte, 4096), 4<<20)
	for scan.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scan.Text(), "data:"))
		if gjson.Get(line, "type").String() != "response.completed" {
			continue
		}
		r := gjson.Get(line, "response")
		if !valueModelMatch(r.Get("model").String(), model) || r.Get("status").String() != "completed" {
			break
		}
		u := r.Get("usage")
		read := u.Get("input_tokens_details.cached_tokens").Int()
		write := u.Get("input_tokens_details.cache_creation_tokens").Int()
		t := valueTokens{u.Get("input_tokens").Int() - read - write, u.Get("output_tokens").Int(), read, write}
		text := r.Get(`output.#(type=="message").content.#(type=="output_text").text`).String()
		if t[0] < 0 || t[1] <= 0 || read < 0 || write < 0 || !u.Get("input_tokens").Exists() || text == "" {
			break
		}
		return t, text, nil
	}
	return valueTokens{}, "", errors.New("模型、完成状态或用量无法核对")
}

func valueTask(session, lines int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Review this synthetic warehouse project %d. Each bin should have a unique increasing ID and nonnegative units.\n", session)
	b.WriteString("const bins = [\n")
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "  {id:%d, sku:'test-%d-%d', units:%d},\n", i, session, i, (i*7)%37-1)
	}
	b.WriteString("];\nfunction count(rows) { return rows.reduce((s,r)=>s+r.units); }\nFind the bug. Give a minimal JS patch and one edge-case test. Keep it under 150 words.")
	return b.String()
}

func (p *valueProbe) allowed(ctx context.Context) bool {
	var ok bool
	err := p.v.db.QueryRowContext(ctx, `SELECT NOT cancelled AND ended IS NULL AND p.revision=s.revision FROM quota.value_probes p CROSS JOIN quota.value_settings s WHERE p.id=$1`, p.id).Scan(&ok)
	if err != nil || !ok {
		return false
	}
	a, e := p.v.test.accountRepo.GetByID(ctx, p.a.ID)
	if e != nil || !probeEligible(a, p.tier, p.model.ID) {
		return false
	}
	p.a = a
	token, e := p.v.cache.Get(ctx, ValueLeaseKey(a.ID)).Result()
	return e == nil && token == p.token
}

func (p *valueProbe) request(ctx context.Context, input []map[string]string) (valueTokens, string, error) {
	target, f := p.v.test.resolveOpenAIResponsesTestTarget(ctx, p.a)
	if f != "" || !target.isOAuth {
		return valueTokens{}, "", errors.New("账号授权不可用")
	}
	payload := createOpenAITestPayload(p.model.ID, true)
	payload["input"] = input
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequestWithContext(ctx, "POST", "/", nil)
	resp, f := p.v.test.sendOpenAIResponsesTestRequest(&gin.Context{Request: req}, p.a, target, body)
	if f != "" || resp == nil {
		return valueTokens{}, "", errors.New("请求失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return valueTokens{}, "", fmt.Errorf("上游 HTTP %d", resp.StatusCode)
	}
	return valueResponse(resp.Body, p.model.ID)
}

func valueWait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (p *valueProbe) run(ctx context.Context) string {
	// Freshly read quota after drain. Establish the first observed rising edge
	// before counting priced work. All warm-up usage still counts against caps.
	if !valueWait(ctx, 2*time.Second) {
		return "已取消"
	}
	w, e := p.v.read(ctx, p.a.ID, p.tier)
	if e != nil || w.ResetAt != p.begin.ResetAt || w.UsedPercent != p.begin.UsedPercent {
		return "起始额度不稳定"
	}
	var targetCache, targetOutput float64
	e = p.v.db.QueryRowContext(ctx, `SELECT coalesce(sum(cache_read_tokens)::float8/nullif(sum(input_tokens+cache_creation_tokens+cache_read_tokens),0),0),
 coalesce(sum(output_tokens)::float8/nullif(sum(input_tokens+cache_creation_tokens+cache_read_tokens+output_tokens),0),0)
 FROM usage_logs WHERE created_at>now()-interval '14 days' AND coalesce(nullif(upstream_model,''),model)=$1 AND NOT long_context_billing_applied AND coalesce(service_tier,'') IN ('','default','auto','standard')`, p.model.ID).Scan(&targetCache, &targetOutput)
	if e != nil {
		return "读取参考负载失败"
	}
	var input []map[string]string
	base := -1.
	session := 0
	for i := 0; i < p.c.MaxRequests; i++ {
		if ctx.Err() != nil || !p.allowed(ctx) {
			return "任务已取消或账号状态变化"
		}
		t := p.sample.Tokens
		total := float64(t[0] + t[2] + t[3])
		if i%p.c.Turns == 0 || total > 0 && targetOutput > 0 && float64(t[2])/total > targetCache+.05 {
			session++
			input = []map[string]string{{"role": "user", "content": valueTask(session, p.c.Lines)}}
		} else {
			prompt := []string{"A test with empty bins failed. Fix it and show the changed lines.", "Add table-driven tests for invalid quantities and duplicate IDs.", "Review performance and simplify your patch.", "Explain the remaining edge cases in a short list."}[i%4]
			if targetOutput > 0 && float64(t[1]) > targetOutput*(total+float64(t[1])) {
				prompt += " Limit your answer to 60 words."
			}
			input = append(input, map[string]string{"role": "user", "content": prompt})
		}
		reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		p.sent++
		p.uncertain = true
		tokens, text, sendErr := p.request(reqCtx, input)
		cancel()
		if !valueWait(ctx, 2*time.Second) {
			return "已取消"
		}
		w, e = p.v.read(ctx, p.a.ID, p.tier)
		if e != nil || w.ResetAt != p.begin.ResetAt || w.UsedPercent < p.begin.UsedPercent+p.spent {
			return "周额度重置或读数异常"
		}
		p.spent = w.UsedPercent - p.begin.UsedPercent
		p.uncertain = false
		data, _ := json.Marshal(tokens)
		if _, e = p.v.db.ExecContext(ctx, `INSERT INTO quota.value_probe_requests(probe_id,seq,tokens,pct) VALUES($1,$2,$3,$4)`, p.id, p.sent, string(data), w.UsedPercent); e != nil {
			return "记录用量失败"
		}
		if sendErr != nil {
			return sendErr.Error()
		}
		input = append(input, map[string]string{"role": "assistant", "content": text})
		if p.spent > float64(p.c.Target+2) {
			return "超出单次余量"
		}
		if base < 0 {
			if p.spent > 2 {
				return "预热超过预留量"
			}
			if p.spent > 0 {
				base = w.UsedPercent
				p.sample = valueSample{Account: p.a.ID, Tier: p.tier, Model: p.model.ID, Start: time.Now(), Mock: true}
			}
			continue
		}
		p.sample.Tokens.add(tokens)
		p.sample.Requests++
		p.sample.Points = w.UsedPercent - base
		if p.sample.Points < float64(p.c.Target) {
			continue
		}
		if !valueWait(ctx, 3*time.Second) || !p.allowed(ctx) {
			return "已取消"
		}
		end, err := p.v.read(ctx, p.a.ID, p.tier)
		if err == nil && end.ResetAt == w.ResetAt && end.UsedPercent > w.UsedPercent {
			p.spent = end.UsedPercent - p.begin.UsedPercent
		}
		if err != nil || end.ResetAt != w.ResetAt || end.UsedPercent != w.UsedPercent {
			return "尾部读数不稳定"
		}
		p.sample.End = time.Now()
		var overlap bool
		if err := p.v.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM usage_logs WHERE account_id=$1 AND created_at>=(SELECT started FROM quota.value_probes WHERE id=$2))`, p.a.ID, p.id).Scan(&overlap); err != nil || overlap {
			return "检测到其他流量或无法核对隔离状态"
		}
		if _, ok := p.sample.price(p.model); !ok {
			return "用量缺少定价"
		}
		t = p.sample.Tokens
		total = float64(t[0] + t[2] + t[3])
		if total <= 0 {
			return "缺少输入用量"
		}
		p.sample.ProxyLoad = targetOutput == 0
		if targetOutput > 0 && (math.Abs(float64(t[2])/total-targetCache) > .05 || math.Abs(float64(t[1])/(total+float64(t[1]))-targetOutput) > .05) {
			return "缓存或输出偏离参考负载"
		}
		return "已完成"
	}
	return "已到请求上限，额度变化不足"
}

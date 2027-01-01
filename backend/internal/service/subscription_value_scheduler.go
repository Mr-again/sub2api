package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func ValueLeaseKey(id int64) string { return fmt.Sprintf("quota:value:lease:%d", id) }
func valueBusy(ctx context.Context, id int64) bool {
	m := activeMonitor.Load()
	if m == nil || m.test == nil || m.test.values == nil || m.test.values.cache == nil {
		return false
	}
	n, e := m.test.values.cache.Exists(ctx, ValueLeaseKey(id)).Result()
	return e != nil || n != 0
}

// Same Redis transaction boundary as regular and live account admission.
// Only positive concurrency accounts participate; unlimited slots bypass Redis.
var valueAcquire = redis.NewScript(`
 if redis.call('ZCARD',KEYS[1])+redis.call('ZCARD',KEYS[2])>0 then return 0 end
 if redis.call('SET',KEYS[3],ARGV[1],'EX',1500,'NX') then return 1 end
 return 0`)
var valueRelease = redis.NewScript(`if redis.call('GET',KEYS[1])==ARGV[1] then return redis.call('DEL',KEYS[1]) end return 0`)

func (v *SubscriptionValue) reserve(ctx context.Context, id int64, token string) bool {
	n, e := valueAcquire.Run(ctx, v.cache, []string{fmt.Sprintf("concurrency:account:%d", id), fmt.Sprintf("concurrency:live:account:%d", id), ValueLeaseKey(id)}, token).Int()
	return e == nil && n == 1
}

func (v *SubscriptionValue) release(key, token string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	valueRelease.Run(ctx, v.cache, []string{key}, token)
}

func (v *SubscriptionValue) notify() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *SubscriptionValue) Action(ctx context.Context, run bool) error {
	tx, e := v.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if run {
		_, e = tx.ExecContext(ctx, "UPDATE quota.value_settings SET manual=true,paused_until=NULL WHERE id=1")
	} else {
		_, e = tx.ExecContext(ctx, "UPDATE quota.value_settings SET manual=false,paused_until=now()+interval '30 minutes',status='已暂停 30 分钟' WHERE id=1")
		if e == nil {
			_, e = tx.ExecContext(ctx, "UPDATE quota.value_probes SET cancelled=true WHERE ended IS NULL")
		}
	}
	if e != nil {
		return e
	}
	if e = tx.Commit(); e == nil {
		v.notify()
	}
	return e
}

func (v *SubscriptionValue) Board(ctx context.Context) (map[string]any, error) {
	c, e := v.Config(ctx)
	if e != nil {
		return nil, e
	}
	list, e := v.Accounts(ctx)
	if e != nil {
		return nil, e
	}
	var history json.RawMessage
	var status string
	var manual bool
	e = v.db.QueryRowContext(ctx, `SELECT status,manual,coalesce((SELECT json_agg(j) FROM
 (SELECT id,tier,model,account_id,started,ended,status,spent,requests FROM quota.value_probes ORDER BY id DESC LIMIT 30) j),'[]')
 FROM quota.value_settings WHERE id=1`).Scan(&status, &manual, &history)
	return map[string]any{"config": c, "accounts": list, "history": history, "status": status, "manual": manual}, e
}

func (v *SubscriptionValue) loop(ctx context.Context) {
	timer := time.NewTicker(5 * time.Minute)
	defer timer.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if e := v.tick(ctx); e != nil && ctx.Err() == nil {
			slog.Warn("subscription value job", "error", e)
		}
		select {
		case <-ctx.Done():
			return
		case <-v.wake:
		case <-timer.C:
		}
	}
}

func valueDay(now time.Time, c ValueConfig) time.Time {
	t := now.In(c.location())
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func (v *SubscriptionValue) tick(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 21*time.Minute)
	defer cancel()
	c, e := v.Config(ctx)
	if e != nil {
		return e
	}
	var manual, paused bool
	var enabledAt time.Time
	e = v.db.QueryRowContext(ctx, `SELECT manual,coalesce(paused_until>now(),false),updated_at FROM quota.value_settings WHERE id=1 AND revision=$1`, c.Revision).Scan(&manual, &paused, &enabledAt)
	if e != nil {
		return e
	}
	// Reap a previous crashed task even when auto-probing has been switched off.
	if _, e = v.db.ExecContext(ctx, `UPDATE quota.value_probes SET ended=started+interval '25 minutes',status='任务中断' WHERE ended IS NULL AND started<now()-interval '25 minutes'`); e != nil {
		return e
	}
	if paused || !c.Enabled && !manual {
		return nil
	}
	token := uuid.NewString()
	const leader = "quota:value:worker"
	ok, e := v.cache.SetNX(ctx, leader, token, 25*time.Minute).Result()
	if e != nil || !ok {
		return e
	}
	defer v.release(leader, token)
	now := time.Now().In(c.location())
	day := valueDay(now, c)
	if !manual && (now.Hour() < c.StartHour || now.Hour() >= c.EndHour) {
		return nil
	}
	r, e := v.Report(ctx, c, day)
	if e != nil {
		return e
	}
	status := "本期已覆盖"
	blocked := ""
	for idx, cell := range r.Cells {
		if cell.Covered {
			continue
		}
		// Stagger the initial backfill across the first coverage period.
		if !manual && !c.SameDay && cell.Last == "" && day.Before(valueDay(enabledAt, c).AddDate(0, 0, (idx/2)%c.Days)) {
			blocked = "首次补样按周期分日安排"
			continue
		}
		var m ValueModel
		for _, mm := range c.Models {
			if mm.Name == cell.Name {
				m = mm
			}
		}
		if !m.priced() {
			blocked = "缺少 API 单价"
			continue
		}
		var recent bool
		e = v.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM quota.value_probes WHERE tier=$1 AND model=$2 AND
 (ended IS NULL OR sample IS NULL AND (ended>now()-interval '2 hours' OR (requests>0 AND started>=$3 AND NOT $4))))`, cell.Tier, m.ID, day, manual).Scan(&recent)
		if e != nil {
			return e
		}
		if recent {
			blocked = "失败冷却中，已发请求的组合当日不再自动重试"
			continue
		}
		ran, msg, e := v.tryProbe(ctx, c, day, cell.Tier, m, token)
		if e != nil {
			return e
		}
		if ran {
			status = msg
			blocked = ""
			if msg == "已完成" {
				v.notify()
			}
			break
		}
		blocked = cell.Name + " " + cell.Tier + " · " + msg
	}
	if blocked != "" {
		status = blocked
	}
	_, e = v.db.ExecContext(ctx, `UPDATE quota.value_settings SET status=$1,manual=false WHERE id=1 AND revision=$2 AND (paused_until IS NULL OR paused_until<=now())`, status, c.Revision)
	return e
}

func valueBudget(c ValueConfig, daily, weekly float64) string {
	need := float64(c.Target) + 2
	if c.DailyLimit > 0 && daily+need > c.DailyLimit {
		return "今日测试余量不足"
	}
	if c.WeeklyLimit > 0 && weekly+need > c.WeeklyLimit {
		return "近 7 天测试余量不足"
	}
	return ""
}

func valueAllowed(c ValueConfig, tier string, a ValueAccount) bool {
	ids := c.ids(tier)
	return a.Tier == tier && (len(ids) == 0 || slices.Contains(ids, a.ID))
}

func probeEligible(a *Account, tier, id string) bool {
	return a != nil && a.QuotaDimensionOrDefault() == QuotaDimensionGlobal && a.IsOpenAIOAuthLike() && !a.IsShadow() && !a.IsSyntheticUITest() && a.IsSchedulable() && a.Concurrency > 0 && feishuPlan(a.GetCredential("plan_type")) == tier && a.IsModelSupported(id) && a.GetMappedModel(id) == id
}

func (v *SubscriptionValue) tryProbe(ctx context.Context, c ValueConfig, day time.Time, tier string, m ValueModel, token string) (bool, string, error) {
	list, e := v.Accounts(ctx)
	if e != nil {
		return false, "", e
	}
	rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	reason := "暂无空闲可用账号"
	for _, info := range list {
		if !valueAllowed(c, tier, info) {
			continue
		}
		a, e := v.test.accountRepo.GetByID(ctx, info.ID)
		if e != nil || !probeEligible(a, tier, m.ID) {
			continue
		}
		var daily, weekly float64
		e = v.db.QueryRowContext(ctx, `SELECT coalesce(sum(spent) FILTER (WHERE started>=$2),0),coalesce(sum(spent),0)
 FROM quota.value_probes WHERE account_id=$1 AND started>=now()-interval '168 hours'`, a.ID, day).Scan(&daily, &weekly)
		if e != nil {
			return false, "", e
		}
		if msg := valueBudget(c, daily, weekly); msg != "" {
			reason = msg
			continue
		}
		if !v.reserve(ctx, a.ID, token) {
			continue
		}
		key := ValueLeaseKey(a.ID)
		begin, err := v.read(ctx, a.ID, tier)
		if err != nil || begin.UsedPercent+float64(c.Target)+2 > 100 || begin.ResetAt <= time.Now().Add(20*time.Minute).Unix() {
			v.release(key, token)
			reason = "额度读数不可用、临近重置或余量不足"
			continue
		}
		defer v.release(key, token)
		var id int64
		e = v.db.QueryRowContext(ctx, `INSERT INTO quota.value_probes(account_id,tier,model,status,revision,spent)
 SELECT $1,$2,$3,'测算中',revision,$4 FROM quota.value_settings WHERE revision=$5 AND (paused_until IS NULL OR paused_until<=now())
 RETURNING id`, a.ID, tier, m.ID, c.Target+2, c.Revision).Scan(&id)
		if errors.Is(e, sql.ErrNoRows) {
			return false, "配置变更", nil
		}
		if e != nil {
			return false, "", e
		}
		stop := day.AddDate(0, 0, 1)
		if c.Enabled && c.EndHour < 24 && time.Now().In(day.Location()).Hour() < c.EndHour {
			stop = time.Date(day.Year(), day.Month(), day.Day(), c.EndHour, 0, 0, 0, day.Location())
		}
		runCtx, cancel := context.WithDeadline(ctx, stop)
		p := &valueProbe{v: v, id: id, a: a, model: m, c: c, tier: tier, token: token, begin: begin}
		status := p.run(runCtx)
		cancel()
		finish, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		var raw any
		if status == "已完成" {
			data, _ := json.Marshal(p.sample)
			raw = string(data)
		}
		if p.uncertain || p.spent == 0 && p.sent > 0 {
			p.spent = float64(c.Target + 2)
			status += "（按预留量计）"
		}
		_, e = v.db.ExecContext(finish, `UPDATE quota.value_probes SET ended=clock_timestamp(),status=CASE WHEN cancelled THEN '已取消' ELSE $2 END,spent=$3,requests=$4,sample=CASE WHEN cancelled THEN NULL ELSE $5::jsonb END WHERE id=$1`, id, status, p.spent, p.sent, raw)
		return true, status, e
	}
	return false, reason, nil
}

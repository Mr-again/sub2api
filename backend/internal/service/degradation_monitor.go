package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/degradationwindow"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const degradationGenerationKey = "degradation.turn"
const degradationKey = "account_degradation_monitor"

var activeMonitor atomic.Pointer[DegradationMonitor]

type degradationSnapshot struct {
	Config DegradationConfig
	States map[int64]degradationState
	Stats  map[int64]degradationStats
}

type DegradationMonitor struct {
	db          *sql.DB
	accounts    AccountRepository
	test        *AccountTestService
	window      *degradationwindow.Window
	events      chan degradationSignal
	wake        chan struct{}
	stop        context.CancelFunc
	done        chan struct{}
	workers     sync.WaitGroup
	mu          sync.Mutex
	snapshot    atomic.Pointer[degradationSnapshot]
	lastCleanup time.Time
}

func (s *AccountTestService) DegradationMonitor() *DegradationMonitor { return s.monitor }

func currentDegradationState(id int64) degradationState {
	if m := activeMonitor.Load(); m != nil {
		v := m.snapshot.Load()
		if v.Config.Enabled {
			return v.States[id]
		}
	}
	return degradationState{}
}

func degradationBlocked(id int64) bool {
	return currentDegradationState(id).Blocked
}

func (m *DegradationMonitor) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func notifyDegradationQuota(id int64) {
	if m := activeMonitor.Load(); m != nil && m.snapshot.Load().States[id].Waiting {
		m.notify()
	}
}

func isDegradationQuotaError(msg string) bool {
	msg = strings.ToLower(msg)
	for _, part := range []string{"insufficient_quota", "usage_limit_reached", "usage limit", "quota exceeded", "quota exhausted", "out of credits", "exceeded your current quota"} {
		if strings.Contains(msg, part) {
			return true
		}
	}
	return false
}

// Observe each real upstream attempt before Ops sampling, even if the gateway
// retries it successfully. A WS connection carries multiple logical requests.
func observeDegradation(c *gin.Context, ev OpsUpstreamErrorEvent) {
	m := activeMonitor.Load()
	if m == nil || ev.Platform != PlatformOpenAI || ev.AccountID <= 0 {
		return
	}
	cfg := m.snapshot.Load().Config
	if !cfg.Enabled || !slices.Contains(cfg.Codes, ev.UpstreamStatusCode) {
		return
	}
	if ev.UpstreamStatusCode == 429 && isDegradationQuotaError(ev.Message+" "+ev.Detail+" "+ev.UpstreamResponseBody) {
		return
	}
	key := fmt.Sprintf("degradation.seen.%d", ev.AccountID)
	generation := c.GetInt(degradationGenerationKey)
	if prev, exists := c.Get(key); exists && prev == generation {
		return
	}
	c.Set(key, generation)
	var group int64
	if v, ok := c.Get("api_key"); ok {
		if k, ok := v.(*APIKey); ok && k != nil && k.GroupID != nil {
			group = *k.GroupID
		}
	}
	select {
	case m.events <- degradationSignal{At: time.Now().UnixMilli(), Account: ev.AccountID, Group: group, Code: ev.UpstreamStatusCode}:
	default:
		slog.Warn("degradation signal queue full")
	}
}

func (m *DegradationMonitor) start() {
	ctx, cancel := context.WithCancel(context.Background())
	m.stop = cancel
	m.snapshot.Store(&degradationSnapshot{Config: DefaultDegradationConfig()})
	activeMonitor.Store(m)
	m.tick(ctx)
	m.workers.Go(func() { m.collect(ctx) })
	if m.test != nil && m.test.values != nil {
		m.workers.Go(func() { m.test.values.loop(ctx) })
	}
	go func() {
		defer close(m.done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				m.workers.Wait()
				return
			case <-m.wake:
			case <-ticker.C:
			}
			m.tick(ctx)
		}
	}()
}

func (m *DegradationMonitor) collect(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case first := <-m.events:
			batch := []degradationSignal{first}
			for len(m.events) > 0 && len(batch) < 512 {
				batch = append(batch, <-m.events)
			}
			if err := m.window.Add(ctx, batch); err != nil {
				slog.Warn("degradation signal write failed", "error", err)
			}
		}
	}
}

func (m *DegradationMonitor) shutdown() {
	if m == nil || m.stop == nil {
		return
	}
	activeMonitor.CompareAndSwap(m, nil)
	m.stop()
	<-m.done
}

type degradationJob struct {
	id     int64
	lease  string
	reason string
	counts [3]int
	cfg    DegradationConfig
}

func degradationSupported(a *Account) bool {
	return a.IsOpenAI() && !a.IsSyntheticUITest() && !a.IsShadow() && a.IsModelSupported(degradationModel) &&
		a.GetMappedModel(degradationModel) == degradationModel && (a.IsOAuth() || a.IsOpenAIApiKey() && openai_compat.ShouldUseResponsesAPI(a.Extra))
}

func degradationQuota(a *Account, now time.Time) bool {
	if a.SupportsAccountQuota() && a.IsQuotaExceeded() {
		return true
	}
	for _, w := range []string{"5h", "7d"} {
		if ratio, ok := resolveOpenAIQuotaUtilization(a.Extra, w, now); ok && ratio >= 1 {
			return true
		}
	}
	return false
}

// A quota rejection may arrive before the usage snapshot. Do not spin on the
// previous positive balance: wait for an updated snapshot or an actual reset.
func waitingDegradationQuota(a *Account, s degradationState, now time.Time) bool {
	if degradationQuota(a, now) {
		return true
	}
	if s.QuotaAt == 0 {
		return false
	}
	if stamp, err := parseTime(fmt.Sprint(a.Extra["codex_usage_updated_at"])); err == nil && stamp.UnixMilli() > s.QuotaAt {
		return false
	}
	if a.RateLimitResetAt != nil && a.RateLimitResetAt.UnixMilli() > s.QuotaAt {
		return now.Before(*a.RateLimitResetAt)
	}
	for _, w := range []string{"5h", "7d"} {
		if reset, ok := openAICodexWindowResetAt(a.Extra, w); ok && reset.UnixMilli() > s.QuotaAt && !now.Before(reset) {
			return false
		}
	}
	// Providers without reset metadata can only be checked by a bounded daily probe.
	return now.UnixMilli() < s.QuotaAt+dmDay
}

// Serialize only the short claim / completion transactions, never network I/O.
// A persisted lease fences late results and caps concurrency across replicas.
func (m *DegradationMonitor) change(ctx context.Context, fn func(*sql.Tx, *degradationSnapshot) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(7413328401)"); err != nil {
		return err
	}
	snap := &degradationSnapshot{Config: DefaultDegradationConfig(), States: map[int64]degradationState{}, Stats: m.snapshot.Load().Stats}
	var raw []byte
	err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=$1", degradationKey).Scan(&raw)
	if err == nil {
		if err = json.Unmarshal(raw, &snap.Config); err != nil {
			return err
		}
		if err = snap.Config.Validate(); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT account_id,state FROM account_degradation_states")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s degradationState
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &s); err != nil {
			return err
		}
		snap.States[id] = s
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = fn(tx, snap); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	m.snapshot.Store(snap)
	return nil
}

func (v *degradationSnapshot) put(ctx context.Context, tx *sql.Tx, id int64, s degradationState) error {
	if s == v.States[id] {
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO account_degradation_states(account_id,state) VALUES($1,$2) ON CONFLICT(account_id) DO UPDATE SET state=EXCLUDED.state", id, string(raw))
	v.States[id] = s
	return err
}

func addDegradationCheck(ctx context.Context, tx *sql.Tx, id int64, d degradationCheck) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO account_degradation_checks(account_id,detail) VALUES($1,$2)", id, string(raw))
	return err
}

func (m *DegradationMonitor) tick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	now := time.Now()
	var accounts []Account
	var events []degradationSignal
	eligible := make(map[int64]bool)
	if cfg := m.snapshot.Load().Config; cfg.Enabled {
		var err error
		accounts, err = m.accounts.ListByPlatform(ctx, PlatformOpenAI)
		if err != nil {
			slog.Warn("degradation account scan failed", "error", err)
			return
		}
		// The manual switch is independent of temporary rate limits and monitor isolation.
		for i := range accounts {
			a := &accounts[i]
			eligible[a.ID] = a.Schedulable && degradationSupported(a)
		}
		lookback := max(15, max(cfg.Windows[2], cfg.GroupWindow))
		events, err = m.window.Read(ctx, now.Add(-time.Duration(lookback)*time.Minute).UnixMilli())
		if err != nil {
			slog.Warn("degradation signals unavailable", "error", err)
		}
	}
	var jobs []degradationJob
	err := m.change(ctx, func(tx *sql.Tx, v *degradationSnapshot) error {
		if !v.Config.Enabled {
			return nil
		}
		if accounts == nil && !m.snapshot.Load().Config.Enabled {
			m.notify()
			return nil
		}
		if now.Sub(m.lastCleanup) > time.Hour {
			if _, err := tx.ExecContext(ctx, "DELETE FROM account_degradation_checks WHERE created_at < $1", now.AddDate(0, 0, -v.Config.RetentionDays)); err != nil {
				return err
			}
			m.lastCleanup = now
		}
		events = slices.DeleteFunc(events, func(e degradationSignal) bool { return !eligible[e.Account] })
		v.Stats = degradationStatsFor(v.Config, v.States, events, now.UnixMilli())
		remaining := v.Config.Parallel
		for id, s := range v.States {
			if !eligible[id] && (s.Lease != "" || s.Pending != "") {
				s.cancelPending()
				if err := v.put(ctx, tx, id, s); err != nil {
					return err
				}
			}
			if s.LeaseUntil > now.UnixMilli() {
				remaining--
			}
		}
		var ready []int64
		for i := range accounts {
			a := &accounts[i]
			if !eligible[a.ID] {
				continue
			}
			s := v.States[a.ID]
			s.plan(v.Config, v.Stats[a.ID], now.UnixMilli(), waitingDegradationQuota(a, s, now))
			if err := v.put(ctx, tx, a.ID, s); err != nil {
				return err
			}
			if s.Pending != "" && !s.Waiting && s.Lease == "" {
				ready = append(ready, a.ID)
			}
		}
		slices.SortStableFunc(ready, func(a, b int64) int { return v.States[a].priority() - v.States[b].priority() })
		for _, id := range ready {
			if remaining <= 0 {
				break
			}
			s := v.States[id]
			s.Lease = uuid.NewString()
			s.LeaseUntil = now.Add(time.Duration(v.Config.Timeout*3+90) * time.Second).UnixMilli()
			if err := v.put(ctx, tx, id, s); err != nil {
				return err
			}
			jobs = append(jobs, degradationJob{id, s.Lease, s.Pending, v.Stats[id].Counts, v.Config})
			remaining--
		}
		return nil
	})
	if err != nil {
		slog.Warn("degradation scan failed", "error", err)
		return
	}
	for _, job := range jobs {
		m.workers.Go(func() { m.run(parent, job) })
	}
}

// Preserve confirmed isolation and history across a manual pause.
func (s *degradationState) cancelPending() {
	s.Pending = ""
	s.Lease = ""
	s.LeaseUntil = 0
}

func (s degradationState) priority() int {
	switch {
	case s.Pending == "manual" || s.Blocked:
		return 0
	case s.Pending == "periodic":
		return 2
	default:
		return 1
	}
}

func (m *DegradationMonitor) run(ctx context.Context, job degradationJob) {
	d := m.probe(ctx, job)
	d.At = time.Now().UnixMilli()
	save, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if d.Result != "cancelled" {
		if a, err := m.accounts.GetByID(save, job.id); err == nil && (a == nil || !a.Schedulable || !a.IsActive()) {
			d.Result = "cancelled"
		}
	}
	err := m.change(save, func(tx *sql.Tx, v *degradationSnapshot) error {
		s := v.States[job.id]
		if s.Lease != job.lease {
			return nil
		}
		if !v.Config.Enabled || ctx.Err() != nil || d.Result == "cancelled" {
			s.cancelPending()
		} else {
			s.finish(v.Config, d)
			if err := addDegradationCheck(save, tx, job.id, d); err != nil {
				return err
			}
		}
		return v.put(save, tx, job.id, s)
	})
	if err != nil {
		slog.Error("degradation check save failed", "account", job.id, "error", err)
	}
	m.notify()
}

func (m *DegradationMonitor) probe(ctx context.Context, j degradationJob) degradationCheck {
	d := degradationCheck{Reason: j.reason, Counts: j.counts, Model: degradationModel, Effort: defaultCandyEvalReasoningEffort, Result: "error"}

	for i := 1; i <= 3; i++ {
		if i > 1 {
			select {
			case <-ctx.Done():
				d.Result = "cancelled"
				return d
			case <-time.After(5 * time.Second):
			}
		}
		v := m.snapshot.Load()
		if !v.Config.Enabled || v.States[j.id].Lease != j.lease {
			d.Result = "cancelled"
			return d
		}
		attempt, cancel := context.WithTimeout(ctx, time.Duration(j.cfg.Timeout)*time.Second)
		a, err := m.accounts.GetByID(attempt, j.id)
		if err == nil && a != nil && (!a.Schedulable || valueBusy(ctx, j.id)) {
			cancel()
			d.Result = "cancelled"
			return d
		}
		if err != nil || a == nil || !a.IsActive() || !degradationSupported(a) {
			cancel()
			d.Error = "accountError"
			return d
		}
		if degradationQuota(a, time.Now()) {
			cancel()
			d.Result = "quota"
			return d
		}
		target, failure := m.test.resolveOpenAIResponsesTestTarget(attempt, a)
		if failure != "" || target.chatCompletionsBaseURL != "" {
			cancel()
			d.Error = "credentials"
			return d
		}
		payload, _ := json.Marshal(createOpenAICandyEvalPayload(d.Model, d.Effort, target.isOAuth, target.officialAPIKey))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(attempt, "POST", "/", nil)
		c.Set(accountTestBackgroundKey, true)
		result, failure, retry := m.test.runOpenAICandyEvalOnce(c, a, target, payload, i)
		cancel()
		if retry || failure != "" {
			d.Error = "upstream"
			if strings.HasPrefix(failure, "API returned ") && len(failure) >= 16 {
				d.Error = failure[13:16]
			}
			if isDegradationQuotaError(failure) || degradationQuota(a, time.Now()) {
				d.Result = "quota"
				d.Error = ""
			}
			return d
		}
		result.Answer = "" // keep metrics, never store generated text or upstream errors
		d.Runs = append(d.Runs, result)
		if result.Correct {
			d.Result = "ok"
			return d
		}
	}
	d.Result = "bad"
	return d
}

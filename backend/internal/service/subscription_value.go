package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type SubscriptionValue struct {
	db    *sql.DB
	cache *redis.Client
	test  *AccountTestService
	quota interface {
		QueryUsage(context.Context, int64) (*OpenAIQuotaUsage, error)
	}
	wake chan struct{}
}

func (s *AccountTestService) SubscriptionValue() *SubscriptionValue { return s.values }

var valueNames = []string{"luna6", "astra6.3", "sol6.2", "terra6.1"}
var valueTiers = []string{"plus", "pro"}

type ValueModel struct {
	Name, ID string
	Enabled  bool
	// USD per million uncached input, output, cache read and cache write.
	Prices [4]float64
}
type ValueConfig struct {
	Enabled, SameDay                                                     bool
	Days, Minimum, Target, StartHour, EndHour, MaxRequests, Turns, Lines int
	Zone, PriceVersion                                                   string
	DailyLimit, WeeklyLimit                                              float64
	Plus, Pro                                                            []int64
	Models                                                               []ValueModel
	Revision                                                             int64
}

func defaultValueConfig() ValueConfig {
	c := ValueConfig{Days: 3, Minimum: 1, Target: 5, StartHour: 16, EndHour: 24, MaxRequests: 30, Turns: 5, Lines: 80, Zone: "Asia/Shanghai", PriceVersion: "v1", Plus: []int64{}, Pro: []int64{}}
	for i, id := range []string{"gpt-6-luna", "gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-terra"} {
		p := (&PricingService{}).matchOpenAIModel(id)
		c.Models = append(c.Models, ValueModel{Name: valueNames[i], ID: id, Enabled: true, Prices: [4]float64{p.InputCostPerToken * 1e6, p.OutputCostPerToken * 1e6, p.CacheReadInputTokenCost * 1e6, p.CacheCreationInputTokenCost * 1e6}})
	}
	return c
}

var valueModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)

func (c ValueConfig) Validate() error {
	if _, e := time.LoadLocation(c.Zone); e != nil || c.Zone == "" || c.Zone == "Local" {
		return errors.New("请填写有效的业务时区")
	}
	if c.Days < 1 || c.Days > 7 || c.Minimum < 1 || c.Minimum > 5 || c.Target < 1 || c.Target > 10 || c.StartHour < 0 || c.EndHour > 24 || c.StartHour >= c.EndHour || c.MaxRequests < 1 || c.MaxRequests > 200 || c.Turns < 2 || c.Turns > 12 || c.Lines < 10 || c.Lines > 500 || c.DailyLimit < 0 || c.WeeklyLimit < 0 || c.DailyLimit > 100 || c.WeeklyLimit > 100 || len(c.Models) != 4 || len(c.PriceVersion) == 0 || len(c.PriceVersion) > 48 {
		return errors.New("请检查周期、目标、时段、限额和负载参数")
	}
	seen := map[string]bool{}
	count := 0
	for i, m := range c.Models {
		if m.Name != valueNames[i] || !valueModelPattern.MatchString(m.ID) || seen[m.ID] {
			return errors.New("请检查模型名称及上游 ID，不能重复")
		}
		seen[m.ID] = true
		for _, p := range m.Prices {
			if p < 0 || p > 1e7 {
				return errors.New("单价超出范围")
			}
		}
		if m.Enabled {
			count++
			if c.Enabled && !m.priced() {
				return fmt.Errorf("请先为 %s 配置输入、输出和缓存读取单价", m.Name)
			}
		}
	}
	if count == 0 {
		return errors.New("至少选择一个模型")
	}
	return nil
}

func (m ValueModel) priced() bool              { return m.Prices[0] > 0 && m.Prices[1] > 0 && m.Prices[2] > 0 }
func (c ValueConfig) location() *time.Location { loc, _ := time.LoadLocation(c.Zone); return loc }
func (c ValueConfig) ids(t string) []int64 {
	if t == "plus" {
		return c.Plus
	}
	return c.Pro
}

func (v *SubscriptionValue) Config(ctx context.Context) (ValueConfig, error) {
	var raw []byte
	var rev int64
	err := v.db.QueryRowContext(ctx, "SELECT config,revision FROM quota.value_settings WHERE id=1").Scan(&raw, &rev)
	c := defaultValueConfig()
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if rev == 0 && v.test != nil && v.test.openaiGatewayService != nil {
		b := v.test.openaiGatewayService.billingService
		if b != nil && b.pricingService != nil {
			for i, m := range c.Models {
				if p := b.pricingService.GetIdentifiedModelPricing(m.ID); p != nil && p.InputCostPerToken > 0 && p.OutputCostPerToken > 0 && p.CacheReadInputTokenCost > 0 {
					c.Models[i].Prices = [4]float64{p.InputCostPerToken * 1e6, p.OutputCostPerToken * 1e6, p.CacheReadInputTokenCost * 1e6, p.CacheCreationInputTokenCost * 1e6}
				}
			}
		}
	}
	c.Revision = rev
	return c, err
}

var ErrValueConflict = errors.New("配置已修改，请刷新后再操作")

type ValueAccount struct {
	ID         int64
	Name, Tier string
}

func (v *SubscriptionValue) Accounts(ctx context.Context) ([]ValueAccount, error) {
	rows, e := v.db.QueryContext(ctx, `SELECT id,name,quota.plan_key(credentials->>'plan_type') FROM accounts WHERE deleted_at IS NULL AND platform='openai' AND type IN ('oauth','setup-token') AND quota_dimension='global' AND quota.plan_key(credentials->>'plan_type') IN ('plus','pro') ORDER BY id`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	list := []ValueAccount{}
	for rows.Next() {
		var a ValueAccount
		if e = rows.Scan(&a.ID, &a.Name, &a.Tier); e != nil {
			return nil, e
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func (v *SubscriptionValue) Save(ctx context.Context, c ValueConfig) error {
	if e := c.Validate(); e != nil {
		return e
	}
	list, e := v.Accounts(ctx)
	if e != nil {
		return e
	}
	tiers := map[int64]string{}
	for _, a := range list {
		tiers[a.ID] = a.Tier
	}
	for _, t := range valueTiers {
		for _, id := range c.ids(t) {
			if tiers[id] != t {
				return ErrValueConflict
			}
		}
	}
	if c.Plus == nil {
		c.Plus = []int64{}
	}
	if c.Pro == nil {
		c.Pro = []int64{}
	}
	raw, e := json.Marshal(c)
	if e != nil {
		return e
	}
	r, e := v.db.ExecContext(ctx, `UPDATE quota.value_settings SET config=$1,revision=revision+1,
 updated_at=CASE WHEN coalesce((config->>'Enabled')::boolean,false) THEN updated_at ELSE now() END,manual=false,status='' WHERE id=1 AND revision=$2`, string(raw), c.Revision)
	if e != nil {
		return e
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return ErrValueConflict
	}
	v.notify()
	return nil
}

type valueTokens [4]int64

func (t *valueTokens) add(b valueTokens) {
	for i, x := range b {
		t[i] += x
	}
}

type valueSample struct {
	Account           int64
	Tier, Model, Date string
	Start, End        time.Time
	Tokens            valueTokens
	Requests          int
	Points            float64
	Mock              bool
	ProxyLoad         bool
}

func (s valueSample) price(m ValueModel) (float64, bool) {
	if !m.priced() {
		return 0, false
	}
	cost := 0.
	for i, n := range s.Tokens {
		if n > 0 && m.Prices[i] <= 0 {
			return 0, false
		}
		cost += float64(n) * m.Prices[i] / 1e6
	}
	return cost, cost > 0
}

type valueSummary struct {
	Monthly, USD, Points            float64
	Count, Accounts, Requests, Days int
	Mock                            bool
	ProxyLoad                       bool
	Tokens                          valueTokens
	Samples                         []valueSample
}
type valueCell struct {
	Name, Tier, Last, Due, Reason string
	Day, Week                     *valueSummary
	Covered                       bool
	Available                     int
}
type valueReport struct {
	Date, Zone, PriceVersion string
	Days, Minimum, Covered   int
	SameDay                  bool
	Cells                    []valueCell
}

// Accept only a complete ISO snapshot suffix on an exact configured ID.
func valueModelMatch(actual, id string) bool {
	if actual == id {
		return true
	}
	if len(actual) != len(id)+11 || !strings.HasPrefix(actual, id+"-") {
		return false
	}
	_, err := time.Parse(time.DateOnly, actual[len(id)+1:])
	return err == nil
}

func summarizeValue(samples []valueSample, m ValueModel, minCount int) *valueSummary {
	var fallback *valueSummary
	for _, mock := range []bool{false, true} {
		a := &valueSummary{Mock: mock}
		accounts := map[int64]bool{}
		days := map[string]bool{}
		for _, s := range samples {
			if s.Mock != mock {
				continue
			}
			cost, ok := s.price(m)
			if !ok {
				continue
			}
			a.ProxyLoad = a.ProxyLoad || s.ProxyLoad
			a.Samples = append(a.Samples, s)
			a.Points += s.Points
			a.USD += cost
			a.Requests += s.Requests
			a.Tokens.add(s.Tokens)
			accounts[s.Account] = true
			days[s.Date] = true
		}
		if a.Points == 0 {
			continue
		}
		a.Monthly = a.USD * 100 / a.Points * 30 / 7
		a.Accounts = len(accounts)
		a.Days = len(days)
		a.Count = len(a.Samples)
		if a.Count >= minCount {
			return a
		}
		if fallback == nil {
			fallback = a
		}
	}
	return fallback
}

func buildValueReport(c ValueConfig, day time.Time, all []valueSample) valueReport {
	date := day.Format(time.DateOnly)
	start := day.AddDate(0, 0, 1-c.Days).Format(time.DateOnly)
	r := valueReport{Date: date, Zone: c.Zone, Days: c.Days, Minimum: c.Minimum, SameDay: c.SameDay, PriceVersion: c.PriceVersion}
	complete := map[string]int{}
	for _, m := range c.Models {
		if !m.Enabled {
			continue
		}
		for _, tier := range valueTiers {
			cell := valueCell{Name: m.Name, Tier: tier}
			var daily, weekly []valueSample
			var dates []string
			counts := map[string]int{}
			if !m.priced() {
				cell.Reason = "待配置单价"
			}
			for _, s := range all {
				if !valueModelMatch(s.Model, m.ID) || s.Tier != tier || s.Date > date || s.Date < day.AddDate(0, 0, -6).Format(time.DateOnly) || s.Points < math.Min(5, float64(c.Target)) || s.Mock && s.Points < float64(c.Target) {
					continue
				}
				if _, ok := s.price(m); !ok {
					cell.Reason = "缺少单价"
					continue
				}
				weekly = append(weekly, s)
				if s.Date == date {
					daily = append(daily, s)
				}
				if s.Date >= start {
					dates = append(dates, s.Date)
					counts[s.Date]++
				}
				if s.Date > cell.Last {
					cell.Last = s.Date
				}
			}
			for d, n := range counts {
				if n >= c.Minimum {
					complete[d]++
				}
			}
			cell.Day = summarizeValue(daily, m, c.Minimum)
			cell.Week = summarizeValue(weekly, m, c.Minimum)
			cell.Available = len(dates)
			if c.SameDay {
				cell.Available = counts[date]
			}
			cell.Covered = len(dates) >= c.Minimum
			if cell.Covered {
				slices.Sort(dates)
				l, _ := time.Parse(time.DateOnly, dates[len(dates)-c.Minimum])
				cell.Due = l.AddDate(0, 0, c.Days).Format(time.DateOnly)
			} else {
				cell.Due = date
			}
			r.Cells = append(r.Cells, cell)
		}
	}
	last := ""
	for d, n := range complete {
		if n == len(r.Cells) && d > last {
			last = d
		}
	}
	for i := range r.Cells {
		cell := &r.Cells[i]
		if c.SameDay {
			cell.Covered = last != "" || cell.Available >= c.Minimum
			cell.Due = date
			if last != "" {
				l, _ := time.Parse(time.DateOnly, last)
				cell.Due = l.AddDate(0, 0, c.Days).Format(time.DateOnly)
			}
		}
		if cell.Covered {
			r.Covered++
		}
	}
	return r
}

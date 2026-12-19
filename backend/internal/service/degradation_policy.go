package service

import (
	"errors"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/degradationwindow"
)

const degradationModel = "gpt-6.3-astra"

// All persisted timestamps are Unix milliseconds. Recovery offsets are absolute
// relative to the first failed round, never relative to the previous attempt.
const (
	dmMinute = int64(time.Minute / time.Millisecond)
	dmDay    = 1440 * dmMinute
)

type DegradationConfig struct {
	Enabled         bool   `json:"enabled"`
	Codes           []int  `json:"codes"`
	Windows         [3]int `json:"windows"`
	Counts          [3]int `json:"counts"`
	GroupWindow     int    `json:"group_window"`
	GroupSize       int    `json:"group_size"`
	GroupCount      int    `json:"group_count"`
	AlertPercent    int    `json:"alert_percent"`
	Parallel        int    `json:"parallel"`
	Cooldown        int    `json:"cooldown"`
	Followup        bool   `json:"followup"`
	SevereCount     int    `json:"severe_count"`
	FollowupMinutes int    `json:"followup_minutes"`
	PeriodHours     int    `json:"period_hours"`
	Timeout         int    `json:"timeout"`
	Recovery        [4]int `json:"recovery"`
	RetentionDays   int    `json:"retention_days"`
}

func DefaultDegradationConfig() DegradationConfig {
	return DegradationConfig{Codes: []int{429, 503, 529}, Windows: [3]int{2, 5, 15}, Counts: [3]int{5, 8, 12},
		GroupWindow: 5, GroupSize: 3, GroupCount: 4, AlertPercent: 20, Parallel: 10, Cooldown: 30,
		Followup: true, SevereCount: 20, FollowupMinutes: 60, PeriodHours: 24, Timeout: 180,
		Recovery: [4]int{3, 60, 180, 1440}, RetentionDays: 30}
}

func (c DegradationConfig) Validate() error {
	if len(c.Codes) == 0 || len(c.Codes) > 3 {
		return errors.New("select 1–3 upstream error codes")
	}
	for i, v := range c.Codes {
		if (v != 429 && v != 503 && v != 529) || slices.Contains(c.Codes[:i], v) {
			return errors.New("invalid or duplicate error code")
		}
	}
	for i, v := range c.Windows {
		if v < 1 || v > 60 || c.Counts[i] < 2 || c.Counts[i] > 10000 || i > 0 && v <= c.Windows[i-1] {
			return errors.New("use increasing windows (1–60 minutes) and counts of 2–10000")
		}
	}
	for i, v := range c.Recovery {
		if v < 1 || v > 1440 || i > 0 && v <= c.Recovery[i-1] {
			return errors.New("use increasing recovery offsets (1–1440 minutes)")
		}
	}
	if c.GroupWindow < 1 ||
		c.GroupWindow > 60 ||
		c.GroupSize < 2 ||
		c.GroupSize > 1000 ||
		c.GroupCount < 2 ||
		c.GroupCount > 10000 ||
		c.AlertPercent < 1 ||
		c.AlertPercent > 100 ||
		c.Parallel < 1 ||
		c.Parallel > 50 ||
		c.Cooldown < 1 ||
		c.Cooldown > 1440 ||
		c.PeriodHours < 1 ||
		c.PeriodHours > 24 ||
		c.Timeout < 10 ||
		c.Timeout > 600 ||
		c.SevereCount < 2 ||
		c.SevereCount > 10000 ||
		c.FollowupMinutes < 1 ||
		c.FollowupMinutes > 1440 ||
		c.RetentionDays < 1 ||
		c.RetentionDays > 365 {
		return errors.New("monitor settings outside allowed range")
	}
	return nil
}

type degradationCheck struct {
	At     int64                `json:"at"`
	Reason string               `json:"reason"`
	Result string               `json:"result"`
	Counts [3]int               `json:"counts"` // 429, 503, 529 over the last 15 minutes
	Runs   []CandyEvalRunResult `json:"runs"`
	Error  string               `json:"error,omitempty"`
	Model  string               `json:"model"`
	Effort string               `json:"effort"`
}

type degradationState struct {
	Last        *degradationCheck `json:"last,omitempty"`
	Checked     int64             `json:"checked"`
	Blocked     bool              `json:"blocked"`
	Since       int64             `json:"since"`
	Recovered   int64             `json:"recovered"`
	RecoveryAt  int64             `json:"recovery_at"`
	RetryAt     int64             `json:"retry_at"`
	Unavailable bool              `json:"unavailable"`
	QuotaAt     int64             `json:"quota_at"`
	Waiting     bool              `json:"waiting"`
	FollowAt    int64             `json:"follow_at"`
	Incident    int64             `json:"incident"`
	Consumed    int64             `json:"consumed"`
	Pending     string            `json:"pending"`
	Lease       string            `json:"lease,omitempty"`
	LeaseUntil  int64             `json:"lease_until"`
}

// A quota-only hold protects the first request after reset. It should not
// count as an incident or affect a shadow's independent allowance.
func (s degradationState) isolated() bool {
	return s.Blocked && (s.Since != 0 || s.Unavailable)
}

func (s degradationState) next(c DegradationConfig) int64 {
	switch {
	case s.Unavailable:
		return 0
	case s.RetryAt > 0:
		return s.RetryAt
	case s.Since > 0:
		return s.RecoveryAt
	case s.Checked == 0:
		return 0
	}
	next := s.Checked + int64(c.PeriodHours)*60*dmMinute
	if c.Followup && s.FollowAt > 0 {
		next = min(s.FollowAt, next)
	}
	return next
}

func (s *degradationState) finish(c DegradationConfig, check degradationCheck) {
	now := check.At
	s.Lease = ""
	s.LeaseUntil = 0
	s.Pending = ""
	s.Last = &check
	if check.Result == "quota" {
		s.QuotaAt = now
		s.Waiting = true
		s.Blocked = true
		s.Pending = check.Reason
		return
	}
	s.QuotaAt = 0
	s.Waiting = false
	if check.Result == "error" {
		if check.Reason == "anomaly" || check.Reason == "group" {
			s.Incident = now
		}
		if s.RetryAt != 0 || s.Unavailable {
			s.Unavailable = true
			s.Blocked = true
			s.RetryAt = 0
		} else {
			s.RetryAt = now + 10*dmMinute
		}
		return
	}
	s.Consumed = now
	s.Checked = now
	s.RetryAt = 0
	s.Unavailable = false
	s.FollowAt = 0
	if check.Result == "ok" {
		if s.Blocked {
			s.Recovered = now
		}
		s.Blocked = false
		s.Since = 0
		s.RecoveryAt = 0
		if check.Reason == "anomaly" || check.Reason == "group" || check.Reason == "retry" && s.Incident > 0 {
			s.Incident = now
			if c.Followup && sumCounts(check.Counts) >= c.SevereCount {
				s.FollowAt = now + int64(c.FollowupMinutes)*dmMinute
			}
		} else {
			s.Incident = 0
		}
		return
	}
	s.Blocked = true
	s.Incident = 0
	if s.Since == 0 {
		s.Since = now
	}
	for _, offset := range c.Recovery {
		if due := s.Since + int64(offset)*dmMinute; due > now {
			s.RecoveryAt = due
			return
		}
	}
	s.RecoveryAt = s.Since + ((now-s.Since)/dmDay+1)*dmDay
}

func sumCounts(n [3]int) int { return n[0] + n[1] + n[2] }

type degradationSignal = degradationwindow.Event
type degradationStats struct {
	Counts  [3]int
	Windows [3]int
	Group   bool
}

func degradationStatsFor(c DegradationConfig, states map[int64]degradationState, events []degradationSignal, now int64) map[int64]degradationStats {
	stats := make(map[int64]degradationStats)
	groups := map[int64]map[int64]int{}
	for _, ev := range events {
		idx := slices.Index([]int{429, 503, 529}, ev.Code)
		if idx < 0 || !slices.Contains(c.Codes, ev.Code) {
			continue
		}
		age := now - ev.At
		item := stats[ev.Account]
		if age <= 15*dmMinute {
			item.Counts[idx]++
		}
		if ev.At > states[ev.Account].Consumed {
			for i, w := range c.Windows {
				if age <= int64(w)*dmMinute {
					item.Windows[i]++
				}
			}
			if ev.Group > 0 && ev.Code != 429 && age <= int64(c.GroupWindow)*dmMinute {
				if groups[ev.Group] == nil {
					groups[ev.Group] = map[int64]int{}
				}
				groups[ev.Group][ev.Account]++
			}
		}
		stats[ev.Account] = item
	}
	for _, accounts := range groups {
		n := 0
		for _, count := range accounts {
			if count >= c.GroupCount {
				n++
			}
		}
		if n < c.GroupSize {
			continue
		}
		for id, count := range accounts {
			if count >= c.GroupCount {
				item := stats[id]
				item.Group = true
				stats[id] = item
			}
		}
	}
	return stats
}

func (s *degradationState) plan(c DegradationConfig, stats degradationStats, now int64, quota bool) {
	if s.Lease != "" {
		if now < s.LeaseUntil {
			return
		}
		s.Lease = ""
		s.LeaseUntil = 0
	}
	if s.Unavailable && s.Pending != "manual" {
		return
	}
	if s.Pending == "" {
		switch {
		case s.Waiting:
			s.Pending = "periodic"
		case s.RetryAt > 0:
			if now >= s.RetryAt {
				s.Pending = "retry"
			}
		case s.Since > 0:
			if now >= s.RecoveryAt {
				s.Pending = "recovery"
			}
		default:
			// A burst can grow severe after the first successful probe. Never keep
			// extending a follow-up while the incident continues.
			if c.Followup && s.Incident > 0 && now-s.Incident <= 15*dmMinute && sumCounts(stats.Counts) >= c.SevereCount {
				s.FollowAt = s.Incident + int64(c.FollowupMinutes)*dmMinute
			}
			if s.Incident == 0 || now >= s.Incident+int64(c.Cooldown)*dmMinute {
				for i, n := range stats.Windows {
					if n >= c.Counts[i] {
						s.Pending = "anomaly"
					}
				}
				if stats.Group {
					s.Pending = "group"
				}
			}
			if c.Followup && s.FollowAt > 0 && now >= s.FollowAt {
				s.Pending = "followup"
			}
			if s.Pending == "" && (s.Checked == 0 || now >= s.Checked+int64(c.PeriodHours)*60*dmMinute) {
				s.Pending = "periodic"
			}
		}
	}
	if s.Pending != "" {
		s.Waiting = quota
		if quota {
			s.Blocked = true
		}
	}
}

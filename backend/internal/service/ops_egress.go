package service

import (
	"context"
	"errors"
	"sync"
	"time"
)

type EgressKey struct {
	WebSocket                   bool
	Minute                      time.Time
	Platform, Model, IP         string
	GroupID, AccountID, ProxyID int64
}

type EgressMetric struct {
	EgressKey
	AccountName, ProxyName               string
	Attempts, Limited, Overloaded, Other int64
	Last429                              *time.Time
}

type EgressRow struct {
	Key      string     `json:"key"`
	Name     string     `json:"name"`
	Attempts int64      `json:"attempts"`
	Limited  int64      `json:"limited"`
	Accounts int64      `json:"accounts"`
	Last     *time.Time `json:"last"`
}
type EgressPoint struct {
	Time     time.Time `json:"time"`
	IP       string    `json:"ip"`
	Attempts int64     `json:"attempts"`
	Limited  int64     `json:"limited"`
}
type EgressReport struct {
	Rows    []EgressRow   `json:"rows"`
	Trend   []EgressPoint `json:"trend"`
	Summary EgressRow     `json:"summary"`
	Exits   int64         `json:"exits"`
	Bucket  int           `json:"bucket"`
	Start   time.Time     `json:"start"`
	End     time.Time     `json:"end"`
}
type EgressStore interface {
	RecordEgress(EgressMetric)
	FlushEgress()
	ReadEgress(context.Context, *OpsDashboardFilter, string, string, int) (*EgressReport, error)
}

func (s *OpsService) GetEgress(ctx context.Context, f *OpsDashboardFilter, dim, ip string, step int) (*EgressReport, error) {
	store, ok := s.opsRepo.(EgressStore)
	if !ok {
		return nil, errors.New("egress store unavailable")
	}
	return store.ReadEgress(ctx, f, dim, ip, step)
}

type egressContextKey struct{}
type egressContext struct {
	sync.Mutex
	store      EgressStore
	route      EgressMetric
	httpStatus int
	stage      string
	lastIP     string
	observed   int64
}

func (s *OpsService) WithEgress(ctx context.Context) context.Context {
	if store, ok := s.opsRepo.(EgressStore); ok && s.IsMonitoringEnabled(ctx) {
		return context.WithValue(ctx, egressContextKey{}, &egressContext{store: store})
	}
	return ctx
}
func egressFrom(ctx context.Context) *egressContext {
	e, _ := ctx.Value(egressContextKey{}).(*egressContext)
	return e
}
func SelectEgress(ctx context.Context, a *Account, group int64, model string) {
	e := egressFrom(ctx)
	if e == nil || a == nil {
		return
	}
	id, name := opsUpstreamProxyAttribution(a)
	e.Lock()
	defer e.Unlock()
	e.route = EgressMetric{EgressKey: EgressKey{AccountID: a.ID, GroupID: group, Platform: a.Platform, Model: model}, ProxyName: name, AccountName: a.Name}
	if id != nil {
		e.route.ProxyID = *id
	}
	e.httpStatus = 0
	e.stage = ""
	e.lastIP = ""
	e.observed = 0
}
func setEgressModel(ctx context.Context, model string) {
	if e := egressFrom(ctx); e != nil {
		e.Lock()
		e.route.Model = model
		e.Unlock()
	}
}

// Freeze route before dispatch. Retries and recovered failures each count once.
func EgressAttempt(ctx context.Context, id int64) (EgressMetric, EgressStore) {
	e := egressFrom(ctx)
	if e == nil || id <= 0 {
		return EgressMetric{}, nil
	}
	e.Lock()
	defer e.Unlock()
	if e.route.AccountID != id {
		return EgressMetric{}, nil
	}
	return e.route, e.store
}
func NoteEgress(ctx context.Context, ip string, at int64) {
	if e := egressFrom(ctx); e != nil {
		e.Lock()
		e.lastIP = ip
		e.observed = at
		e.Unlock()
	}
}
func attachEgress(ctx context.Context, ev *OpsUpstreamErrorEvent) {
	if e := egressFrom(ctx); e != nil {
		e.Lock()
		defer e.Unlock()
		if ev.AccountID != e.route.AccountID || ev.Stage == "account_auth" {
			return
		}
		ev.ObservedHTTPStatus = e.httpStatus
		ev.HTTPStage = e.stage
		if e.lastIP != "" {
			ev.EgressIP = e.lastIP
			ev.EgressObserved = e.observed
			ev.EgressSource = "probe"
		}
	}
}

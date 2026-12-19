package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

func (m *DegradationMonitor) Config() DegradationConfig { return m.snapshot.Load().Config }
func (m *DegradationMonitor) Configure(ctx context.Context, c DegradationConfig) error {
	if err := c.Validate(); err != nil {
		return err
	}
	err := m.change(ctx, func(tx *sql.Tx, v *degradationSnapshot) error {
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO settings(key,value,updated_at) VALUES($1,$2,now()) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=now()", degradationKey, string(raw)); err != nil {
			return err
		}
		if !c.Enabled {
			for id, s := range v.States {
				s.Lease = ""
				s.LeaseUntil = 0
				s.Pending = ""
				s.Incident = 0
				s.FollowAt = 0
				s.Consumed = time.Now().UnixMilli()
				if err := v.put(ctx, tx, id, s); err != nil {
					return err
				}
			}
		}
		v.Config = c
		return nil
	})
	if err == nil {
		m.notify()
	}
	return err
}

type degradationRow struct {
	ID          int64            `json:"id"`
	Name        string           `json:"name"`
	Groups      []string         `json:"groups"`
	Supported   bool             `json:"supported"`
	Schedulable bool             `json:"schedulable"`
	State       degradationState `json:"state"`
	Counts      [3]int           `json:"counts"`
	Next        int64            `json:"next"`
}

type degradationAlert struct {
	Group    string `json:"group"`
	Total    int    `json:"total"`
	Blocked  int    `json:"blocked"`
	Critical bool   `json:"critical"`
}

type DegradationBoard struct {
	Enabled  bool               `json:"enabled"`
	Accounts []degradationRow   `json:"accounts"`
	Alerts   []degradationAlert `json:"alerts"`
}

func (m *DegradationMonitor) Board(ctx context.Context) (DegradationBoard, error) {
	v := m.snapshot.Load()
	board := DegradationBoard{Enabled: v.Config.Enabled, Accounts: []degradationRow{}, Alerts: []degradationAlert{}}
	if !board.Enabled {
		return board, nil
	}
	accounts, err := m.accounts.ListByPlatform(ctx, PlatformOpenAI)
	if err != nil {
		return board, err
	}
	groups := map[int64]degradationAlert{}
	for i := range accounts {
		a := &accounts[i]
		if !a.Schedulable {
			continue
		}
		s := v.States[a.ID]
		s.Lease = ""
		r := degradationRow{ID: a.ID, Name: a.Name, Groups: []string{}, Supported: degradationSupported(a), Schedulable: a.Schedulable, State: s, Counts: v.Stats[a.ID].Counts, Next: s.next(v.Config)}
		for _, g := range a.Groups {
			if g == nil {
				continue
			}
			r.Groups = append(r.Groups, g.Name)
			if !r.Supported {
				continue
			}
			x := groups[g.ID]
			x.Group = g.Name
			x.Total++
			if s.isolated() {
				x.Blocked++
			}
			groups[g.ID] = x
		}
		board.Accounts = append(board.Accounts, r)
	}
	for _, x := range groups {
		// A high custom warning threshold must never suppress a critical alert.
		x.Critical = x.Blocked*100 >= 50*x.Total
		if x.Critical || x.Blocked*100 >= v.Config.AlertPercent*x.Total {
			board.Alerts = append(board.Alerts, x)
		}
	}
	return board, nil
}

func (m *DegradationMonitor) History(ctx context.Context, id int64) ([]degradationCheck, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT detail FROM account_degradation_checks WHERE account_id=$1 ORDER BY id DESC LIMIT 100", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []degradationCheck{}
	for rows.Next() {
		var raw []byte
		var d degradationCheck
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

var ErrDegradationAction = errors.New("monitor disabled, account ineligible, busy or already released")

func (m *DegradationMonitor) Action(ctx context.Context, id int64, release bool) error {
	a, err := m.accounts.GetByID(ctx, id)
	if err != nil || a == nil || !a.Schedulable || !a.IsOpenAI() || !release && (!a.IsActive() || !degradationSupported(a)) {
		return ErrDegradationAction
	}
	err = m.change(ctx, func(tx *sql.Tx, v *degradationSnapshot) error {
		s := v.States[id]
		now := time.Now().UnixMilli()
		if !v.Config.Enabled || s.LeaseUntil > now || release && !s.Blocked {
			return ErrDegradationAction
		}
		if release {
			d := degradationCheck{At: now, Reason: "manual", Result: "released"}
			s = degradationState{Checked: now, Consumed: now, Last: &d, Recovered: now}
			if err := addDegradationCheck(ctx, tx, id, d); err != nil {
				return err
			}
		} else {
			s.Pending = "manual"
		}
		return v.put(ctx, tx, id, s)
	})
	if err == nil {
		m.notify()
	}
	return err
}

package main

import (
	"context"
	"errors"
	"time"
)

// A single ephemeral run shares the normal Doctor tick and remote trust path.
// It never enters the saved catalogue, scheduled history or incident source.
type doctorQuick struct {
	State         string         `json:"state"`
	Target        doctorRequest  `json:"target"`
	Rows          []doctorResult `json:"rows"`
	Total         int            `json:"total"`
	cfg           doctorConfig
	cancel        context.CancelFunc
	catalogueETag string
}

func newDoctorQuick(store catalogueReader, c doctorConfig) (*doctorQuick, error) {
	if len(c.Targets) != 1 || c.Automatic || c.Notify {
		return nil, errors.New("INVALID_QUICK_TARGET")
	}
	normalized, targets, err := validateDoctorConfig(c)
	if err != nil {
		return nil, err
	}
	if len(normalized.Observers) > 0 {
		s, e := store.Get()
		if e != nil {
			return nil, errors.New("CATALOG_UNAVAILABLE")
		}
		for _, o := range normalized.Observers {
			t, ok := manualTarget(s, o.ConnectionID)
			if !ok || t.C.Protocol != "ssh" {
				return nil, errors.New("OBSERVER_SSH_CONNECTION_REQUIRED")
			}
		}
	}
	return &doctorQuick{State: "queued", Target: targets[0], Rows: []doctorResult{}, Total: 1 + len(normalized.Observers), cfg: normalized}, nil
}
func (d *doctorState) quickBusyLocked() bool {
	return d.quick != nil && (d.quick.State == "queued" || d.quick.State == "running")
}
func (d *doctorState) quickViewLocked(etag string, catalogOK bool) *doctorQuick {
	if d.quick == nil {
		return nil
	}
	q := *d.quick
	q.Rows = append([]doctorResult{}, d.quick.Rows...)
	for i, v := range q.Rows {
		if v.ObserverID != doctorLocal && (!catalogOK || etag != q.catalogueETag) {
			q.Rows[i].doctorWire = doctorObserverError(q.Target, "CATALOG_CHANGED")
		}
	}
	return &q
}
func (d *doctorState) runQuick(ctx context.Context, m *monitor, store catalogueReader, q *doctorQuick) {
	defer func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if q.cancel != nil {
			q.cancel()
			q.cancel = nil
		}
		if ctx.Err() != nil && len(q.Rows) < q.Total {
			q.State = "stopped"
		} else {
			q.State = "completed"
		}
	}()
	// The normal saved round is excluded until this one finishes. No extra scheduler.
	s, e := store.Get()
	if e == nil {
		d.mu.Lock()
		q.catalogueETag = s.Current.ETag
		d.mu.Unlock()
	}
	round := time.Now().UTC().Format(time.RFC3339Nano)
	add := func(o doctorObserver, v doctorWire) {
		if ctx.Err() != nil {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		q.Rows = append(q.Rows, doctorResult{v, o.ConnectionID, o.LocationLabel, round})
	}
	if ctx.Err() != nil {
		return
	}
	add(doctorObserver{doctorLocal, q.cfg.LocalLabel}, runDoctorLocal(ctx, q.Target))
	for _, o := range q.cfg.Observers {
		if ctx.Err() != nil {
			return
		}
		if e != nil {
			add(o, doctorObserverError(q.Target, "CATALOG_UNAVAILABLE"))
			continue
		}
		rows, code := m.runDoctorRemote(ctx, d.trust, store, s, o, []doctorRequest{q.Target})
		v, ok := rows[q.Target.ID]
		if !ok {
			if code == "" {
				code = "OBSERVER_RESPONSE_MISSING"
			}
			v = doctorObserverError(q.Target, code)
		}
		add(o, v)
	}
}

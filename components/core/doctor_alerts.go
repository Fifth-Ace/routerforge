package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
)

// Consume the existing Server Manager snapshot on the existing device tick.
// No probes, second scheduler, public relay, or SSH credentials in Core.
type doctorAlertRound struct {
	Config struct {
		Notify      bool `json:"notify"`
		IntervalSec int  `json:"intervalSec"`
		Observers   []struct {
			ConnectionID string `json:"connectionId"`
		} `json:"observers"`
	} `json:"config"`
	Targets []struct {
		ID   string `json:"id"`
		Spec string `json:"spec"`
	} `json:"targets"`
	Running       bool      `json:"running"`
	Queued        bool      `json:"queued"`
	RoundID       string    `json:"roundId"`
	CompletedAt   time.Time `json:"completedAt"`
	CatalogueETag string    `json:"catalogueETag"`
	Progress      int       `json:"progress"`
	Total         int       `json:"total"`
	ConfigError   string    `json:"configError"`
	Cells         []struct {
		TargetID   string `json:"targetId"`
		ObserverID string `json:"observerId"`
		History    []struct {
			RoundID    string    `json:"roundId"`
			Status     string    `json:"status"`
			FinishedAt time.Time `json:"finishedAt"`
		} `json:"history"`
	} `json:"cells"`
}

type doctorIncident struct {
	ID, Target      string
	Since, Observed time.Time
	Confirmed       bool
}
type doctorAlertTracker struct {
	mu               sync.Mutex
	incidents        map[string]doctorIncident
	scope, lastRound string
	started          time.Time
	notify, online   bool
	freshness        time.Duration
}

var coreDoctorAlerts = &doctorAlertTracker{incidents: map[string]doctorIncident{}, started: time.Now().UTC()}

// Only a complete round with one current result for every target and observer
// can prove a difference or recovery. Missing/failed observers are unknown.
func (d *doctorAlertTracker) accept(v doctorAlertRound, now time.Time) []platformevents.Event {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.online = true
	d.notify = v.Config.Notify
	if v.ConfigError != "" {
		d.online = false
		return nil
	}
	if len(v.Targets) > 16 || len(v.Config.Observers) > 3 {
		return nil
	}
	targets := map[string]string{}
	observers := map[string]bool{"local": true}
	for _, o := range v.Config.Observers {
		if o.ConnectionID == "" || observers[o.ConnectionID] {
			return nil
		}
		observers[o.ConnectionID] = true
	}
	keys := []string{}
	for _, t := range v.Targets {
		if len(t.ID) != 24 || len(t.Spec) > 1400 {
			return nil
		}
		if _, ok := targets[t.ID]; ok {
			return nil
		}
		targets[t.ID] = t.Spec
		keys = append(keys, "t:"+t.ID)
	}
	for id := range observers {
		keys = append(keys, "o:"+id)
	}
	sort.Strings(keys)
	scope := strings.Join(keys, "|") + "|" + v.CatalogueETag
	if scope != d.scope {
		d.incidents = map[string]doctorIncident{}
		d.scope = scope
		d.lastRound = ""
	}
	if len(targets) == 0 || len(observers) < 2 || v.Running || v.Queued || v.RoundID == "" || v.RoundID == d.lastRound || v.Total != len(targets)*len(observers) || v.Progress != v.Total || len(v.Cells) > 64 {
		return nil
	}
	start, err := time.Parse(time.RFC3339Nano, v.RoundID)
	if err != nil || start.After(now) || v.CompletedAt.IsZero() || v.CompletedAt.Before(start) || v.CompletedAt.After(now) {
		return nil
	}
	type counts struct {
		up, down, unknown int
	}
	per := map[string]counts{}
	seen := map[string]bool{}
	for _, c := range v.Cells {
		if _, ok := targets[c.TargetID]; !ok || !observers[c.ObserverID] || len(c.History) == 0 || len(c.History) > 20 {
			return nil
		}
		key := c.TargetID + "/" + c.ObserverID
		if seen[key] {
			return nil
		}
		seen[key] = true
		h := c.History[len(c.History)-1]
		if h.RoundID != v.RoundID || h.FinishedAt.IsZero() {
			return nil
		}
		row := per[c.TargetID]
		switch h.Status {
		case "up":
			row.up++
		case "down", "http-error":
			row.down++
		case "observer-error", "unsupported":
			row.unknown++
		default:
			return nil
		}
		per[c.TargetID] = row
	}
	if len(seen) != v.Total {
		return nil
	}
	// Do not replay a round completed before this Core was started, or a stale round.
	if v.CompletedAt.Before(d.started) || now.Sub(v.CompletedAt) > 2*time.Minute {
		return nil
	}
	d.lastRound = v.RoundID
	interval := v.Config.IntervalSec
	if interval < 300 || interval > 86400 {
		interval = 3600
	}
	d.freshness = time.Duration(2*interval) * time.Second
	var out []platformevents.Event
	for id, spec := range targets {
		c := per[id]
		old, open := d.incidents[id]
		if c.unknown > 0 {
			if open {
				old.Confirmed = false
				d.incidents[id] = old
			}
			continue
		}
		if c.up > 0 && c.down > 0 {
			if open {
				old.Observed = v.CompletedAt
				old.Confirmed = true
				d.incidents[id] = old
				continue
			}
			incident, e := platformevents.NewEventID()
			if e != nil {
				continue
			}
			d.incidents[id] = doctorIncident{ID: incident, Target: spec, Since: v.CompletedAt, Observed: v.CompletedAt, Confirmed: true}
			out = append(out, platformevents.Event{Time: v.CompletedAt, Component: "network-tools", Type: "network-doctor.divergence", Severity: platformevents.Warning, Message: "network-doctor.divergence", ObjectID: id, IncidentID: incident, Context: map[string]any{"notify": d.notify}})
		} else if open && c.up == len(observers) {
			delete(d.incidents, id)
			out = append(out, platformevents.Event{Time: v.CompletedAt, Component: "network-tools", Type: "network-doctor.recovered", Severity: platformevents.Info, Message: "network-doctor.recovered", ObjectID: id, IncidentID: old.ID, Recovery: true, Context: map[string]any{"notify": d.notify}})
		}
		if open && c.up == 0 {
			old.Confirmed = false
			d.incidents[id] = old
		}
		// All points down is not a recovery. Leave any prior difference unconfirmed.
	}
	return out
}
func (d *doctorAlertTracker) unavailable() { d.mu.Lock(); d.online = false; d.mu.Unlock() }
func (d *doctorAlertTracker) alerts(now time.Time) []healthAlert {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []healthAlert{}
	for id, x := range d.incidents {
		fresh := "stale"
		if d.online && x.Confirmed && !now.Before(x.Observed) && now.Sub(x.Observed) <= d.freshness {
			fresh = "fresh"
		}
		out = append(out, healthAlert{ID: "network-doctor:" + id, Component: "network-tools", Severity: platformevents.Warning, State: "active", Message: "network-doctor.divergence", Since: x.Since, AgeSeconds: int64(now.Sub(x.Since).Seconds()), Context: map[string]any{"source": "network-doctor", "target": x.Target, "incident_id": x.ID, "freshness": fresh, "notification_muted": !d.notify || !coreLegacyAlertRules.permits("network")}})
	}
	return out
}
func readDoctorAlertRound(ctx context.Context) (doctorAlertRound, error) {
	var out doctorAlertRound
	socket, ok := activeModuleSocket("server-manager")
	if !ok {
		return out, fmt.Errorf("server manager unavailable")
	}
	transport := moduleTransport(socket)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/network-doctor", strings.NewReader(`{"action":"view"}`))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out, fmt.Errorf("doctor HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil || len(b) > 4<<20 {
		return out, fmt.Errorf("doctor response unavailable")
	}
	err = json.Unmarshal(b, &out)
	return out, err
}
func tickDoctorAlerts(now time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	v, err := readDoctorAlertRound(ctx)
	if err != nil {
		coreDoctorAlerts.unavailable()
		return
	}
	for _, e := range coreDoctorAlerts.accept(v, time.Now().UTC()) {
		emitPlatformEvent(e)
	}
}

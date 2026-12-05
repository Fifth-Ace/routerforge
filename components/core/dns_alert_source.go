package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
)

const dnsAlertMaxRows = 128
const dnsAlertFreshness = 3 * time.Minute

type dnsAlertRow struct {
	Key, Label, Status string
	At                 time.Time
}
type dnsAlertEntry struct {
	Row      dnsAlertRow
	ID       string
	Since    time.Time
	Severity platformevents.Severity
	Fresh    bool
}
type dnsAlertStore struct {
	mu     sync.Mutex
	rows   map[string]dnsAlertEntry
	status map[string]string
}

var coreDNSAlerts = &dnsAlertStore{rows: map[string]dnsAlertEntry{}, status: map[string]string{"dns": "unknown", "dns-router": "unknown"}}

func dnsAlertKey(parts ...string) string {
	b, _ := json.Marshal(parts)
	d := sha256.Sum256(b)
	return fmt.Sprintf("%x", d[:16])
}
func dnsAlertFresh(at, now time.Time) bool {
	return !at.IsZero() && !at.After(now.Add(10*time.Second)) && now.Sub(at) <= dnsAlertFreshness
}
func parseDNSAlertRows(module string, b []byte, now time.Time) ([]dnsAlertRow, string) {
	var envelope struct {
		Active    *bool  `json:"active"`
		Revision  string `json:"revision"`
		Upstreams []struct {
			ID          string `json:"id"`
			Port        uint16 `json:"port"`
			Profile     string `json:"profile"`
			Protocol    string `json:"protocol"`
			Target      string `json:"target"`
			SNI         string `json:"sni"`
			Health      string `json:"health_status"`
			Status      string `json:"status"`
			LastHealth  string `json:"last_health_check"`
			LastChecked string `json:"last_checked"`
			LastError   string `json:"last_error"`
		} `json:"upstreams"`
	}
	if json.Unmarshal(b, &envelope) != nil || len(envelope.Upstreams) > dnsAlertMaxRows {
		return nil, "unavailable"
	}
	if module == "dns-router" {
		if envelope.Active == nil {
			return nil, "unavailable"
		}
		if !*envelope.Active {
			return nil, "inactive"
		}
		if envelope.Revision == "" {
			return nil, "unavailable"
		}
	}
	if envelope.Upstreams == nil {
		return nil, "unavailable"
	}
	out := make([]dnsAlertRow, 0, len(envelope.Upstreams))
	seen := map[string]bool{}
	for _, u := range envelope.Upstreams {
		var key, label, status, raw string
		if module == "dns" {
			if u.Port == 0 || u.Profile == "Unknown" || u.Target == "unknown" {
				continue
			}
			key = dnsAlertKey(u.Profile, fmt.Sprint(u.Port), u.Protocol, u.Target, u.SNI)
			label = fmt.Sprintf("DNS :%d", u.Port)
			status = u.Health
			raw = u.LastHealth
		} else {
			if u.ID == "" || len(u.ID) > 256 {
				return nil, "unavailable"
			}
			key = dnsAlertKey(envelope.Revision, u.ID)
			label = "Upstream " + key[:8]
			status = u.Status
			raw = u.LastChecked
		}
		if seen[key] {
			return nil, "unavailable"
		}
		seen[key] = true
		at, _ := time.Parse(time.RFC3339Nano, raw)
		if !dnsAlertFresh(at, now) || (status != "UP" && status != "DOWN" && status != "DEGRADED") {
			status = "UNKNOWN"
		}
		if module == "dns-router" && status == "DOWN" && strings.Contains(u.LastError, "DNS_TLS_PIN_MISMATCH") {
			status = "PIN_MISMATCH"
		}
		out = append(out, dnsAlertRow{key, label, status, at})
	}
	return out, "observed"
}
func (s *dnsAlertStore) observe(module string, rows []dnsAlertRow, status string, now time.Time, emit func(platformevents.Event)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status[module] = status
	for k, e := range s.rows {
		if strings.HasPrefix(k, module+":") {
			e.Fresh = false
			s.rows[k] = e
		}
	}
	for _, r := range rows {
		k := module + ":" + r.Key
		e, exists := s.rows[k]
		if exists && r.At.Before(e.Row.At) {
			continue
		}
		if r.Status == "UNKNOWN" {
			continue
		}
		if !exists && r.Status == "UP" {
			continue
		}
		if !exists && len(s.rows) >= dnsAlertMaxRows {
			s.status[module] = "capacity"
			continue
		}
		if r.Status == "UP" {
			if exists && r.At.After(e.Row.At) {
				emit(platformevents.Event{Time: now, Component: module, ObjectID: r.Label, IncidentID: e.ID, Type: "dns.upstream.recovered", Severity: platformevents.Info, Recovery: true, Message: "DNS upstream recovered"})
				delete(s.rows, k)
			}
			continue
		}
		sev := platformevents.Warning
		if r.Status == "DOWN" || r.Status == "PIN_MISMATCH" {
			sev = platformevents.Critical
		}
		typ := "dns.upstream.severity_changed"
		if !exists {
			id, err := platformevents.NewEventID()
			if err != nil {
				continue
			}
			e.ID = id
			e.Since = now
			typ = "dns.upstream.down"
		}
		changed := !exists || sev != e.Severity || (r.Status == "PIN_MISMATCH" && e.Row.Status != r.Status)
		if r.Status == "PIN_MISMATCH" {
			typ = "dns.upstream.pin-mismatch"
		}
		e.Row = r
		e.Severity = sev
		e.Fresh = true
		s.rows[k] = e
		if changed {
			emit(platformevents.Event{Time: now, Component: module, ObjectID: r.Label, IncidentID: e.ID, Type: typ, Severity: sev, Message: "DNS upstream unhealthy"})
		}
	}
	// Removed or inactive endpoints are not proven recovered. Keep them for a bounded
	// period, mark stale, and retire (not resolve) after 24h without fresh evidence.
	for k, e := range s.rows {
		if strings.HasPrefix(k, module+":") && !e.Fresh && now.Sub(e.Row.At) > 24*time.Hour {
			emit(platformevents.Event{Time: now, Component: module, ObjectID: e.Row.Label, IncidentID: e.ID, Type: "dns.upstream.retired", Severity: platformevents.Info, Message: "DNS observation expired"})
			delete(s.rows, k)
		}
	}
}
func (s *dnsAlertStore) snapshot(now time.Time) ([]healthAlert, map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []healthAlert{}
	states := map[string]string{}
	for k, v := range s.status {
		states[k] = v
	}
	for k, e := range s.rows {
		fresh := "stale"
		if e.Fresh && dnsAlertFresh(e.Row.At, now) {
			fresh = "fresh"
		}
		module := strings.SplitN(k, ":", 2)[0]
		age := int64(now.Sub(e.Since).Seconds())
		if age < 0 {
			age = 0
		}
		out = append(out, healthAlert{ID: k, Component: module, Severity: e.Severity, State: "active", Message: "DNS upstream unhealthy", Since: e.Since, AgeSeconds: age, Context: map[string]any{"incident_id": e.ID, "freshness": fresh, "upstream": e.Row.Label, "source": "dns-upstream", "tls_pin_mismatch": e.Row.Status == "PIN_MISMATCH"}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, states
}

// A saved revision or a resumed service may reuse tracker entries. Wait for
// newer evidence rather than attributing a pre-observation result to it.
type dnsAppliedEvidence struct {
	revision string
	since    time.Time
}

func (g *dnsAppliedEvidence) filter(b []byte, rows []dnsAlertRow, status string, now time.Time) []dnsAlertRow {
	if status == "inactive" {
		g.revision = ""
		g.since = time.Time{}
		return rows
	}
	if status != "observed" {
		return rows
	}
	var v struct {
		Revision string `json:"revision"`
	}
	if json.Unmarshal(b, &v) != nil || v.Revision == "" {
		return nil
	}
	if g.revision != v.Revision {
		g.revision = v.Revision
		g.since = now
	}
	for i := range rows {
		if !rows[i].At.After(g.since) {
			rows[i].Status = "UNKNOWN"
		}
	}
	return rows
}
func startDNSAlertObserver() {
	go func() {
		var applied dnsAppliedEvidence
		var f10 dnsF10EventObserver
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			for _, src := range []struct{ module, path string }{{"dns", "/v1/quality?minutes=5"}, {"dns-router", "/v1/service/upstreams/applied-health"}} {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				b, err := foundationReadNative(ctx, src.module, src.path)
				cancel()
				now := time.Now().UTC()
				rows, status := parseDNSAlertRows(src.module, b, now)
				if err != nil {
					rows = nil
					status = "unavailable"
				}
				if src.module == "dns-router" {
					rows = applied.filter(b, rows, status, now)
				}
				coreDNSAlerts.observe(src.module, rows, status, now, emitPlatformEvent)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			b, err := foundationReadNative(ctx, "dns-router", "/v1/service/f10-events")
			cancel()
			if err == nil {
				f10.observe(b, time.Now().UTC(), emitPlatformEvent)
			}
			<-ticker.C
		}
	}()
}

// F10 observations are consumed by the existing DNS observer. No additional
// scheduler, raw URL, domain, MAC, IP or certificate is exported in events.
type dnsF10EventObserver struct {
	epoch    time.Time
	count    uint64
	lastPoll time.Time
	listSeen map[string]time.Time
}

func (o *dnsF10EventObserver) observe(b []byte, now time.Time, emit func(platformevents.Event)) {
	var data struct {
		Active    bool      `json:"active"`
		Epoch     time.Time `json:"epoch"`
		Fallbacks uint64    `json:"failure_fallbacks"`
		Lists     []struct {
			ID        string     `json:"list_id"`
			State     string     `json:"state"`
			Completed *time.Time `json:"completed_at"`
		} `json:"lists"`
	}
	if json.Unmarshal(b, &data) != nil || data.Lists == nil || len(data.Lists) > 64 || data.Epoch.After(now.Add(10*time.Second)) || data.Active && data.Epoch.IsZero() {
		return
	}
	for _, l := range data.Lists {
		if l.ID == "" || len(l.ID) > 40 || l.Completed != nil && l.Completed.After(now.Add(10*time.Second)) {
			return
		}
	}
	if data.Active && !o.epoch.IsZero() && data.Epoch.Equal(o.epoch) && data.Fallbacks > o.count {
		emit(platformevents.Event{Time: now, Component: "dns-router", Severity: platformevents.Info, Type: "dns.fallback.observed", Message: "DNS serial fallback returned a valid DNS response after failure", Context: map[string]any{"count": data.Fallbacks - o.count}})
	}
	o.epoch = data.Epoch
	o.count = data.Fallbacks
	if !data.Active {
		o.epoch = time.Time{}
		o.count = 0
	}
	seen := map[string]time.Time{}
	for _, l := range data.Lists {
		if l.Completed == nil || l.Completed.IsZero() {
			continue
		}
		at := *l.Completed
		key := dnsAlertKey("dns-list", l.ID)
		seen[key] = at
		if o.lastPoll.IsZero() || !at.After(o.lastPoll) || !at.After(o.listSeen[key]) {
			continue
		}
		event := platformevents.Event{Time: now, Component: "dns-router", ObjectID: "DNS list " + key[:8], Severity: platformevents.Info, Type: "dns.list.refreshed", Message: "DNS list draft refreshed; active policy unchanged"}
		switch l.State {
		case "SAVED":
		case "FETCH_FAILED", "REJECTED", "SAVE_FAILED":
			event.Type = "dns.list.refresh_failed"
			event.Severity = platformevents.Warning
			event.Message = "DNS list refresh failed; active policy unchanged"
			event.Context = map[string]any{"state": l.State}
		default:
			continue
		}
		emit(event)
	}
	o.listSeen = seen
	o.lastPoll = now
}

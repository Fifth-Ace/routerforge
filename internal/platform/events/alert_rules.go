package events

import (
	"errors"
	"math"
	"sort"
	"sync"
	"time"
)

// AlertRules is the local numeric extension of the existing event engine.
// The caller supplies measurements from the existing observer and publishes
// transitions into its existing Ring. No independent polling or I/O here.
const AlertRuleCapacity = 128

var AlertKinds = []string{"cpu", "ram", "storage", "thermal"}

type AlertRule struct {
	Enabled         bool    `json:"enabled"`
	Warning         float64 `json:"warning"`
	Critical        float64 `json:"critical"`
	Hysteresis      float64 `json:"hysteresis"`
	DelaySeconds    int     `json:"delay_seconds"`
	RecoverySeconds int     `json:"recovery_seconds"`
}
type AlertRulesConfig struct {
	SchemaVersion int                  `json:"schema_version"`
	Revision      int64                `json:"revision"`
	Rules         map[string]AlertRule `json:"rules"`
}

func DefaultAlertRules() AlertRulesConfig {
	return AlertRulesConfig{SchemaVersion: 1, Revision: 1, Rules: map[string]AlertRule{
		"cpu": {false, 80, 95, 5, 60, 30}, "ram": {false, 80, 95, 5, 60, 30},
		"storage": {true, 80, 90, 0, 0, 0}, "thermal": {true, 80, 90, 0, 0, 0},
	}}
}
func (c AlertRulesConfig) Validate() error {
	if c.SchemaVersion != 1 || c.Revision < 1 || c.Revision >= 1<<53-1 || len(c.Rules) != len(AlertKinds) {
		return errors.New("invalid rule schema or revision")
	}
	for _, k := range AlertKinds {
		r, ok := c.Rules[k]
		max := 100.0
		if k == "thermal" {
			max = 125
		}
		if !ok || !finite(r.Warning) || !finite(r.Critical) || !finite(r.Hysteresis) || r.Warning < 1 || r.Critical <= r.Warning || r.Critical > max || r.Hysteresis < 0 || r.Hysteresis >= r.Warning || r.DelaySeconds < 0 || r.DelaySeconds > 3600 || r.RecoverySeconds < 0 || r.RecoverySeconds > 3600 {
			return errors.New("invalid threshold, hysteresis or delay: " + k)
		}
	}
	return nil
}
func finite(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) }
func copyAlertConfig(c AlertRulesConfig) AlertRulesConfig {
	out := c
	out.Rules = make(map[string]AlertRule, len(c.Rules))
	for k, v := range c.Rules {
		out.Rules[k] = v
	}
	return out
}

type AlertSample struct {
	Key       string
	Label     string
	Value     float64
	Device    string
	FSType    string
	FreeBytes uint64
}
type AlertEpisode struct {
	ID              string     `json:"id,omitempty"`
	Kind            string     `json:"kind"`
	Key             string     `json:"key"`
	Label           string     `json:"label"`
	State           string     `json:"state"`
	Severity        Severity   `json:"severity"`
	Since           time.Time  `json:"since,omitempty"`
	LastObserved    time.Time  `json:"last_observed,omitempty"`
	ChangedAt       time.Time  `json:"changed_at,omitempty"`
	AcknowledgedAt  *time.Time `json:"acknowledged_at,omitempty"`
	Freshness       string     `json:"freshness"`
	Value           float64    `json:"value"`
	PendingSeverity Severity   `json:"pending_severity,omitempty"`
	PendingSince    *time.Time `json:"pending_since,omitempty"`
	Device          string     `json:"device,omitempty"`
	FSType          string     `json:"fs_type,omitempty"`
	FreeBytes       uint64     `json:"free_bytes,omitempty"`
}
type AlertSnapshot struct {
	Config       AlertRulesConfig  `json:"config"`
	Episodes     []AlertEpisode    `json:"episodes"`
	Coverage     map[string]string `json:"coverage"`
	Overflow     bool              `json:"overflow"`
	HistoryScope string            `json:"history_scope"`
}
type alertTrack struct {
	AlertEpisode
	pending   Severity
	pendingAt time.Time
}
type AlertRules struct {
	mu        sync.Mutex
	config    AlertRulesConfig
	tracks    map[string]*alertTrack
	lastBatch map[string]time.Time
	overflow  bool
	emit      func(Event)
}

func NewAlertRules(c AlertRulesConfig, emit func(Event)) (*AlertRules, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &AlertRules{config: copyAlertConfig(c), tracks: map[string]*alertTrack{}, lastBatch: map[string]time.Time{}, emit: emit}, nil
}
func alertStaleAfter(kind string) time.Duration {
	if kind == "storage" {
		return 150 * time.Second
	}
	if kind == "thermal" {
		return 75 * time.Second
	}
	return 45 * time.Second
}
func (a *AlertRules) publish(t *alertTrack, typ string, now time.Time, severity Severity, recovery bool) {
	if a.emit == nil || t.ID == "" {
		return
	}
	eventType := "alert." + typ
	context := map[string]any{"value": t.Value}
	if t.Kind == "storage" {
		context["mount"] = t.Label
		context["used_pct"] = t.Value
		context["device"] = t.Device
		context["fs_type"] = t.FSType
		context["free_bytes"] = t.FreeBytes
	}
	if t.Kind == "thermal" {
		context["sensor"] = t.Label
		context["temp_c"] = t.Value
	}
	// Preserve the existing numeric event vocabulary for legacy consumers.
	if t.Kind == "storage" || t.Kind == "thermal" {
		switch typ {
		case "opened", "severity_changed":
			eventType = "device." + t.Kind + "." + string(severity)
		case "resolved":
			eventType = "device." + t.Kind + ".recovered"
		}
	}
	a.emit(Event{Time: now, Component: t.Kind, Severity: severity, Type: eventType, Message: eventType, ObjectID: t.Key, IncidentID: t.ID, Recovery: recovery, Context: context})
}
func alertLevel(r AlertRule, current Severity, v float64) Severity {
	if v >= r.Critical || current == Critical && v >= r.Critical-r.Hysteresis {
		return Critical
	}
	if v >= r.Warning || (current == Warning || current == Critical) && v >= r.Warning-r.Hysteresis {
		return Warning
	}
	return Info
}

// Replace performs compare-and-save while holding the same lock used by the
// observer. Settings are never committed in RAM if durable save fails.
func (a *AlertRules) Replace(next AlertRulesConfig, now time.Time, save func(AlertRulesConfig) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := next.Validate(); err != nil {
		return err
	}
	if next.Revision != a.config.Revision {
		return errors.New("revision conflict")
	}
	if save == nil {
		return errors.New("missing settings writer")
	}
	next = copyAlertConfig(next)
	next.Revision++
	if err := save(next); err != nil {
		return err
	}
	for id, t := range a.tracks {
		if next.Rules[t.Kind] != a.config.Rules[t.Kind] {
			if t.ID != "" {
				a.publish(t, "retired", now, Info, false)
			}
			delete(a.tracks, id)
		}
	}
	for _, k := range AlertKinds {
		if next.Rules[k] != a.config.Rules[k] {
			delete(a.lastBatch, k)
		}
	}
	a.config = next
	return nil
}

// Missing measurements invalidate a pending interval and mark active episodes
// unknown. They cannot resolve a problem. Stale gaps never count toward delay.
func (a *AlertRules) Observe(kind string, now time.Time, samples []AlertSample) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.config.Rules[kind]
	if !ok || !r.Enabled || now.IsZero() {
		return
	}
	if prev := a.lastBatch[kind]; !prev.IsZero() && !now.After(prev) {
		return
	}
	a.lastBatch[kind] = now
	seen := map[string]bool{}
	for _, s := range samples {
		if len(s.Key) == 0 || len(s.Key) > 256 || len(s.Label) > 256 || !finite(s.Value) || s.Value < -40 || s.Value > 125 || kind != "thermal" && (s.Value < 0 || s.Value > 100) {
			continue
		}
		id := kind + ":" + s.Key
		if seen[id] {
			continue
		}
		seen[id] = true
		t := a.tracks[id]
		if t == nil {
			if len(a.tracks) >= AlertRuleCapacity {
				a.overflow = true
				continue
			}
			t = &alertTrack{AlertEpisode: AlertEpisode{Kind: kind, Key: s.Key, Label: s.Label, State: "normal", Severity: Info}}
			a.tracks[id] = t
		}
		if t.Freshness != "fresh" || (!t.LastObserved.IsZero() && now.Sub(t.LastObserved) > alertStaleAfter(kind)) {
			t.pending = ""
			t.pendingAt = time.Time{}
		}
		t.Value = s.Value
		t.Label = s.Label
		t.Device = s.Device
		t.FSType = s.FSType
		t.FreeBytes = s.FreeBytes
		t.LastObserved = now
		t.Freshness = "fresh"
		level := alertLevel(r, t.Severity, s.Value)
		if level == t.Severity {
			t.pending = ""
			t.pendingAt = time.Time{}
			if t.ID == "" {
				t.State = "normal"
			}
			continue
		}
		if t.pending != level {
			t.pending = level
			t.pendingAt = now
		}
		if t.ID == "" {
			t.State = "pending"
		}
		delay := r.DelaySeconds
		if level == Info || t.Severity == Critical && level == Warning {
			delay = r.RecoverySeconds
		}
		if now.Sub(t.pendingAt) < time.Duration(delay)*time.Second {
			continue
		}
		since := t.pendingAt
		t.pending = ""
		t.pendingAt = time.Time{}
		if level == Info {
			a.publish(t, "resolved", now, Info, true)
			t.ID = ""
			t.State = "normal"
			t.Severity = Info
			t.Since = time.Time{}
			t.ChangedAt = now
			t.AcknowledgedAt = nil
			continue
		}
		if t.ID == "" {
			id, err := NewEventID()
			if err != nil {
				a.overflow = true
				continue
			}
			t.ID = id
			t.State = "active"
			t.Severity = level
			t.Since = since
			t.ChangedAt = now
			a.publish(t, "opened", now, level, false)
		} else {
			t.Severity = level
			t.ChangedAt = now
			a.publish(t, "severity_changed", now, level, false)
		}
	}
	for id, t := range a.tracks {
		if t.Kind != kind || seen[id] {
			continue
		}
		if t.ID == "" {
			delete(a.tracks, id)
			continue
		}
		t.Freshness = "unknown"
		t.pending = ""
		t.pendingAt = time.Time{}
	}
}
func (a *AlertRules) Acknowledge(id string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" {
		return false
	}
	for _, t := range a.tracks {
		if t.ID == id {
			if t.AcknowledgedAt == nil {
				at := now
				t.AcknowledgedAt = &at
				t.State = "acknowledged"
				a.publish(t, "acknowledged", now, Info, false)
			}
			return true
		}
	}
	return false
}
func (a *AlertRules) Enabled(kind string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.config.Rules[kind].Enabled
}
func (a *AlertRules) Snapshot(now time.Time) AlertSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := AlertSnapshot{Config: copyAlertConfig(a.config), Episodes: []AlertEpisode{}, Coverage: map[string]string{}, Overflow: a.overflow, HistoryScope: "core-process"}
	for _, k := range AlertKinds {
		switch {
		case !a.config.Rules[k].Enabled:
			out.Coverage[k] = "disabled"
		case a.lastBatch[k].IsZero():
			out.Coverage[k] = "unknown"
		case now.Sub(a.lastBatch[k]) > alertStaleAfter(k):
			out.Coverage[k] = "stale"
		default:
			out.Coverage[k] = "unknown"
		}
	}
	freshKinds := map[string]bool{}
	missingKinds := map[string]bool{}
	for _, t := range a.tracks {
		row := t.AlertEpisode
		if t.pending != "" {
			at := t.pendingAt
			row.PendingSince = &at
			row.PendingSeverity = t.pending
		}
		if row.AcknowledgedAt != nil {
			at := *row.AcknowledgedAt
			row.AcknowledgedAt = &at
		}
		if now.Sub(row.LastObserved) > alertStaleAfter(row.Kind) {
			row.Freshness = "stale"
		}
		if row.Freshness == "fresh" {
			freshKinds[row.Kind] = true
		} else {
			missingKinds[row.Kind] = true
		}
		out.Episodes = append(out.Episodes, row)
	}
	for _, kind := range AlertKinds {
		if out.Coverage[kind] == "unknown" && freshKinds[kind] {
			if missingKinds[kind] {
				out.Coverage[kind] = "partial"
			} else {
				out.Coverage[kind] = "fresh"
			}
		}
	}
	sort.Slice(out.Episodes, func(i, j int) bool {
		a, b := out.Episodes[i], out.Episodes[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Key < b.Key
	})
	return out
}

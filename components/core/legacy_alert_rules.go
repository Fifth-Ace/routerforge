package main

import (
	"encoding/json"
	"errors"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const legacyAlertRulesPath = "/opt/etc/routerforge/alert-source-rules.json"

var legacyAlertKinds = []string{"module", "network", "watchdog", "dns", "dns-router", "cpu", "ram", "storage", "thermal"}

type legacyAlertConfig struct {
	Revision int64           `json:"revision"`
	Notify   map[string]bool `json:"notify"`
}

func defaultLegacyAlertConfig() legacyAlertConfig {
	c := legacyAlertConfig{1, map[string]bool{}}
	for _, k := range legacyAlertKinds {
		c.Notify[k] = true
	}
	return c
}
func (c legacyAlertConfig) valid() bool {
	if c.Revision < 1 || c.Revision >= 1<<53-1 || len(c.Notify) != len(legacyAlertKinds) {
		return false
	}
	for _, k := range legacyAlertKinds {
		if _, ok := c.Notify[k]; !ok {
			return false
		}
	}
	return true
}
func loadLegacyAlertConfig(path string) (legacyAlertConfig, error) {
	c := defaultLegacyAlertConfig()
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return c, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > managedAlertsLimit {
		return c, errors.New("unsafe source rules")
	}
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(st, actual) {
		return c, errors.New("source rule identity")
	}
	var next legacyAlertConfig
	if decodeManagedAlertJSON(f, &next) != nil || !next.valid() {
		return c, errors.New("source rule schema")
	}
	return next, nil
}
func saveLegacyAlertConfig(path string, c legacyAlertConfig) error {
	if !c.valid() {
		return errors.New("source rule schema")
	}
	p, e := os.Lstat(filepath.Dir(path))
	if e != nil || !p.IsDir() || p.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe directory")
	}
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
			return errors.New("unsafe source rules")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		return e
	}
	return safety.WriteFileAtomic(path, append(b, '\n'), 0600)
}

type legacyAlertRules struct {
	mu        sync.Mutex
	config    legacyAlertConfig
	available bool
	ack       map[string]time.Time
}

var coreLegacyAlertRules *legacyAlertRules

func newLegacyAlertRules(c legacyAlertConfig, ok bool) *legacyAlertRules {
	copy := legacyAlertConfig{Revision: c.Revision, Notify: map[string]bool{}}
	for k, v := range c.Notify {
		copy.Notify[k] = v
	}
	return &legacyAlertRules{config: copy, available: ok, ack: map[string]time.Time{}}
}
func alertSource(component, typ string) string {
	switch {
	case typ == "automation.notification":
		return component
	case strings.HasPrefix(typ, "module.health."):
		return "module"
	case strings.HasPrefix(typ, "dns.upstream."):
		return component
	case strings.HasPrefix(typ, "device.network."), strings.HasPrefix(typ, "network-doctor."):
		return "network"
	case strings.HasPrefix(typ, "device.watchdog."):
		return "watchdog"
	case strings.HasPrefix(typ, "device.storage."), strings.HasPrefix(typ, "device.thermal."), strings.HasPrefix(typ, "alert."):
		return component
	}
	return ""
}
func (s *legacyAlertRules) permits(source string) bool {
	if s == nil || source == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available && s.config.Notify[source]
}
func (s *legacyAlertRules) view() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := legacyAlertConfig{s.config.Revision, map[string]bool{}}
	for k, v := range s.config.Notify {
		c.Notify[k] = v
	}
	return map[string]any{"available": s.available, "config": c}
}
func legacyAlertSource(a healthAlert) string {
	if strings.HasPrefix(a.ID, "module-health:") {
		return "module"
	}
	if a.Context["source"] == "dns-upstream" {
		return a.Component
	}
	switch a.Component {
	case "network", "watchdog", "cpu", "ram", "storage", "thermal":
		return a.Component
	}
	return ""
}

// Decorate copies, not producer-owned context maps. An acknowledgement never
// closes a fault, changes measurements or performs a service action.
func (s *legacyAlertRules) decorate(items []healthAlert) []healthAlert {
	if s == nil {
		return items
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	live := map[string]bool{}
	for i := range items {
		a := &items[i]
		src := legacyAlertSource(*a)
		ctx := map[string]any{}
		for k, v := range a.Context {
			ctx[k] = v
		}
		a.Context = ctx
		id, _ := ctx["incident_id"].(string)
		if id == "" {
			switch src {
			case "module":
				id = coreIncidentLinks.ActiveID("module", a.Component, a.Component)
			case "network", "watchdog":
				id = coreIncidentLinks.ActiveID(src, a.Component, strings.TrimPrefix(a.ID, src+":"))
			}
			if id != "" {
				ctx["incident_id"] = id
			}
		}
		if src != "" {
			ctx["notification_muted"] = !s.available || !s.config.Notify[src]
		}
		if id != "" {
			live[id] = true
			if at, ok := s.ack[id]; ok {
				ctx["acknowledged_at"] = at
			}
		}
	}
	for id := range s.ack {
		if !live[id] {
			delete(s.ack, id)
		}
	}
	return items
}
func (s *legacyAlertRules) acknowledge(id string, items []healthAlert, now time.Time, emit func(platformevents.Event)) bool {
	if !incidentHistoryID.MatchString(id) {
		return false
	}
	s.mu.Lock()
	for _, a := range items {
		if a.Context["incident_id"] != id {
			continue
		}
		src := legacyAlertSource(a)
		if src == "cpu" || src == "ram" || src == "storage" || src == "thermal" {
			s.mu.Unlock()
			return false
		}
		if _, ok := s.ack[id]; ok {
			s.mu.Unlock()
			return true
		}
		if len(s.ack) >= 512 {
			s.mu.Unlock()
			return false
		}
		s.ack[id] = now
		s.mu.Unlock()
		if emit != nil {
			emit(platformevents.Event{Time: now, Component: a.Component, Severity: platformevents.Info, Type: "alert.acknowledged", Message: "alert.acknowledged", IncidentID: id})
		}
		return true
	}
	s.mu.Unlock()
	return false
}
func snapshotUnifiedHealth(now time.Time) ([]healthAlert, map[string]string) {
	a := snapshotActiveModuleHealthAlerts(now)
	a = append(a, snapshotDeviceHealthAlerts(now)...)
	dns, sources := coreDNSAlerts.snapshot(now)
	a = append(a, dns...)
	a = append(a, coreTLSMonitor.alerts(now)...)
	a = append(a, coreDoctorAlerts.alerts(now)...)
	return coreLegacyAlertRules.decorate(a), sources
}
func registerLegacyAlertRules(mux *http.ServeMux, auth *authManager) {
	c, e := loadLegacyAlertConfig(legacyAlertRulesPath)
	s := newLegacyAlertRules(c, e == nil)
	coreLegacyAlertRules = s
	registerLegacyAlertHandlers(mux, s, func(r *http.Request) bool {
		if !auth.authRequired() {
			return true
		}
		u, ok := auth.sessionUser(r)
		return ok && u == "root"
	}, func(c legacyAlertConfig) error { return saveLegacyAlertConfig(legacyAlertRulesPath, c) }, func(now time.Time) []healthAlert { a, _ := snapshotUnifiedHealth(now); return a }, emitPlatformEvent)
}
func registerLegacyAlertHandlers(mux *http.ServeMux, s *legacyAlertRules, authorize func(*http.Request) bool, save func(legacyAlertConfig) error, snapshot func(time.Time) []healthAlert, emit func(platformevents.Event)) {
	reject := func(w http.ResponseWriter, n int, code string) { writeAuthJSON(w, n, map[string]string{"error": code}) }
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		if authorize == nil || !authorize(r) || !sameOriginRequest(r) {
			reject(w, 403, "SOURCE_RULE_FORBIDDEN")
			return false
		}
		mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || mt != "application/json" {
			reject(w, 415, "SOURCE_RULE_JSON_REQUIRED")
			return false
		}
		return true
	}
	mux.HandleFunc("/api/platform/alert-sources", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeAuthJSON(w, 200, s.view())
			return
		}
		if r.Method != http.MethodPost {
			methodNotAllowedJSON(w, http.MethodPost)
			return
		}
		if !allowed(w, r) {
			return
		}
		var c legacyAlertConfig
		if decodeManagedAlertJSON(r.Body, &c) != nil || !c.valid() {
			reject(w, 400, "SOURCE_RULE_INVALID")
			return
		}
		s.mu.Lock()
		if !s.available || c.Revision != s.config.Revision {
			s.mu.Unlock()
			reject(w, 409, "SOURCE_RULE_CONFLICT")
			return
		}
		c.Revision++
		if save == nil || save(c) != nil {
			s.mu.Unlock()
			reject(w, 500, "SOURCE_RULE_SAVE_FAILED")
			return
		}
		s.config = c
		s.mu.Unlock()
		writeAuthJSON(w, 200, s.view())
	})
	mux.HandleFunc("/api/platform/alert-sources/ack", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowedJSON(w, http.MethodPost)
			return
		}
		if !allowed(w, r) {
			return
		}
		var v struct {
			ID string `json:"id"`
		}
		if decodeManagedAlertJSON(r.Body, &v) != nil || !incidentHistoryID.MatchString(v.ID) {
			reject(w, 400, "SOURCE_RULE_ID")
			return
		}
		now := time.Now().UTC()
		if !s.acknowledge(v.ID, snapshot(now), now, emit) {
			reject(w, 409, "SOURCE_RULE_NOT_ACTIVE")
			return
		}
		writeAuthJSON(w, 200, map[string]bool{"ok": true})
	})
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"github.com/Fifth-Ace/routerforge/internal/platform/probe"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const tlsMonitorPath = "/opt/etc/routerforge/tls-monitor.json"
const tlsMonitorLimit = 8
const tlsMonitorInterval = 30 * time.Minute
const tlsMonitorSpacing = time.Minute
const tlsMonitorFreshness = 2 * tlsMonitorInterval

type tlsMonitorTarget struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Enabled      bool   `json:"enabled"`
	Notify       bool   `json:"notify"`
	WarningDays  int    `json:"warning_days"`
	CriticalDays int    `json:"critical_days"`
}

func (t tlsMonitorTarget) key() string { return net.JoinHostPort(t.Host, strconv.Itoa(t.Port)) }
func validTLSMonitorHost(h string) bool {
	if len(h) > 253 || !strings.Contains(h, ".") || net.ParseIP(h) != nil {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	// Refuse single-label/numeric TLD and special local names; public address
	// validation below is authoritative even for ordinary-looking DNS names.
	last := h[strings.LastIndex(h, ".")+1:]
	if last == "local" || last == "localhost" || last == "internal" || last == "onion" || last == "home" || last == "arpa" {
		return false
	}
	for _, c := range last {
		if c >= 'a' && c <= 'z' {
			return true
		}
	}
	return false
}

type tlsMonitorConfig struct {
	SchemaVersion int                `json:"schema_version"`
	Revision      int64              `json:"revision"`
	Targets       []tlsMonitorTarget `json:"targets"`
}

func defaultTLSMonitorConfig() tlsMonitorConfig { return tlsMonitorConfig{1, 1, []tlsMonitorTarget{}} }

// Standard DNS/HTTPS ports and explicitly configured high TLS ports on public hosts.
func validTLSMonitorPort(p int) bool { return p == 443 || p == 853 || p >= 1024 && p <= 65535 }
func (c tlsMonitorConfig) valid() bool {
	if c.SchemaVersion != 1 || c.Revision < 1 || c.Revision >= 1<<53-1 || c.Targets == nil || len(c.Targets) > tlsMonitorLimit {
		return false
	}
	seen := map[string]bool{}
	for _, t := range c.Targets {
		if !validTLSMonitorHost(t.Host) || !validTLSMonitorPort(t.Port) || t.WarningDays < 1 || t.WarningDays > 90 || t.CriticalDays < 1 || t.CriticalDays > t.WarningDays || seen[t.key()] {
			return false
		}
		seen[t.key()] = true
	}
	return true
}
func tlsMonitorClone(c tlsMonitorConfig) tlsMonitorConfig {
	c.Targets = append([]tlsMonitorTarget{}, c.Targets...)
	return c
}
func tlsMonitorSafe(path string) (os.FileInfo, error) {
	d, e := os.Lstat(filepath.Dir(path))
	if e != nil || !d.IsDir() || d.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe TLS settings directory")
	}
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > managedAlertsLimit {
		return nil, errors.New("unsafe TLS settings")
	}
	return st, nil
}
func loadTLSMonitor(path string) (tlsMonitorConfig, error) {
	c := defaultTLSMonitorConfig()
	st, e := tlsMonitorSafe(path)
	if e != nil || st == nil {
		return c, e
	}
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(st, actual) {
		return c, errors.New("TLS settings identity changed")
	}
	var n tlsMonitorConfig
	if decodeManagedAlertJSON(f, &n) != nil || !n.valid() {
		return c, errors.New("invalid TLS settings")
	}
	return n, nil
}
func saveTLSMonitor(path string, c tlsMonitorConfig) error {
	if !c.valid() {
		return errors.New("invalid TLS settings")
	}
	if _, e := tlsMonitorSafe(path); e != nil {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil || len(b)+1 > managedAlertsLimit {
		return errors.New("TLS settings size")
	}
	return safety.WriteFileAtomic(path, append(b, '\n'), 0600)
}

type tlsMonitorObservation struct {
	CheckedAt   time.Time                  `json:"checked_at"`
	Address     string                     `json:"address,omitempty"`
	Status      string                     `json:"status"`
	ErrorClass  string                     `json:"error_class,omitempty"`
	TrustError  string                     `json:"trust_error,omitempty"`
	Verified    bool                       `json:"verified"`
	Certificate *probe.CertificateMetadata `json:"certificate,omitempty"`
}

// Resolve once, verify every IPv4 answer, then dial exactly one vetted literal
// IP. Never use HTTP, client credentials, a proxy, redirect or trust bypass.
func probeTLSMonitor(t tlsMonitorTarget) tlsMonitorObservation {
	out := tlsMonitorObservation{Status: "unavailable"}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", t.Host+".")
	if e != nil || len(ips) == 0 || len(ips) > 32 {
		out.ErrorClass = "dns-unavailable"
		return out
	}
	addresses := []string{}
	for _, ip := range ips {
		if !alertPublicIP(ip) {
			out.ErrorClass = "non-public-address"
			return out
		}
		addresses = append(addresses, ip.String())
	}
	sort.Strings(addresses)
	out.Address = addresses[0]
	r := probe.TLS(ctx, net.JoinHostPort(out.Address, strconv.Itoa(t.Port)), t.Host)
	out.Verified = r.OK
	out.Certificate = r.Certificate
	out.ErrorClass = r.ErrorClass
	out.TrustError = r.TrustError
	if r.OK && r.Certificate != nil {
		out.Status = "verified"
	} else if r.ErrorClass == "tls-certificate" {
		out.Status = "untrusted"
	}
	return out
}

type tlsMonitorTrack struct {
	Observation tlsMonitorObservation
	Attempt     time.Time
	Fingerprint string
	SPKI        string
	Incident    string
	Severity    platformevents.Severity
	Reason      string
	Since       time.Time
}
type tlsMonitorRuntime struct {
	mu        sync.Mutex
	config    tlsMonitorConfig
	available bool
	busy      bool
	nextProbe time.Time
	tracks    map[string]tlsMonitorTrack
	save      func(tlsMonitorConfig) error
	probe     func(tlsMonitorTarget) tlsMonitorObservation
	emit      func(platformevents.Event)
}

var coreTLSMonitor *tlsMonitorRuntime

func newTLSMonitor(c tlsMonitorConfig, available bool, save func(tlsMonitorConfig) error, read func(tlsMonitorTarget) tlsMonitorObservation, emit func(platformevents.Event)) *tlsMonitorRuntime {
	return &tlsMonitorRuntime{config: tlsMonitorClone(c), available: available, tracks: map[string]tlsMonitorTrack{}, save: save, probe: read, emit: emit}
}
func (m *tlsMonitorRuntime) view(now time.Time) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := map[string]any{}
	for k, t := range m.tracks {
		if !t.Observation.CheckedAt.IsZero() {
			rows[k] = map[string]any{"observation": t.Observation, "fresh": tlsMonitorFresh(t.Observation, now), "severity": t.Severity, "reason": t.Reason, "incident_id": t.Incident}
		}
	}
	return map[string]any{"available": m.available, "config": tlsMonitorClone(m.config), "observations": rows, "max_targets": tlsMonitorLimit, "interval_seconds": int(tlsMonitorInterval / time.Second), "min_spacing_seconds": int(tlsMonitorSpacing / time.Second), "source": "routerforge-core", "baseline_scope": "core-process"}
}
func (m *tlsMonitorRuntime) replace(c tlsMonitorConfig) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.available {
		return 503
	}
	if c.Revision != m.config.Revision {
		return 409
	}
	if !c.valid() {
		return 400
	}
	c.Revision++
	if !c.valid() {
		return 400
	}
	if m.save(c) != nil {
		return 500
	}
	next := map[string]tlsMonitorTrack{}
	for _, n := range c.Targets {
		for _, old := range m.config.Targets {
			if n.key() == old.key() && n.Enabled && old.Enabled {
				next[n.key()] = m.tracks[n.key()]
			}
		}
	}
	m.config = tlsMonitorClone(c)
	m.tracks = next
	return 200
}
func tlsMonitorFresh(o tlsMonitorObservation, now time.Time) bool {
	return !o.CheckedAt.IsZero() && !now.Before(o.CheckedAt) && now.Sub(o.CheckedAt) <= tlsMonitorFreshness && (o.Status == "verified" || o.Status == "untrusted")
}
func tlsMonitorSeverity(t tlsMonitorTarget, o tlsMonitorObservation, now time.Time) (platformevents.Severity, string) {
	if o.Status == "untrusted" {
		return platformevents.Critical, "trust"
	}
	if o.Status != "verified" || !o.Verified || o.Certificate == nil {
		return "", ""
	}
	left := o.Certificate.NotAfter.Sub(now)
	if left <= time.Duration(t.CriticalDays)*24*time.Hour {
		return platformevents.Critical, "expiry"
	}
	if left <= time.Duration(t.WarningDays)*24*time.Hour {
		return platformevents.Warning, "expiry"
	}
	return "", ""
}
func (m *tlsMonitorRuntime) event(t tlsMonitorTarget, typ string, severity platformevents.Severity, id string, now time.Time, recovery bool) {
	if m.emit == nil || id == "" {
		return
	}
	m.emit(platformevents.Event{Time: now, Component: "tls", Type: typ, Severity: severity, Message: typ, ObjectID: t.key(), IncidentID: id, Recovery: recovery, Context: map[string]any{"notify": t.Notify}})
}

// Called under lock. Transport errors are observations of reachability, not
// proof that a previous expiry/trust incident has recovered.
func (m *tlsMonitorRuntime) accept(t tlsMonitorTarget, o tlsMonitorObservation, now time.Time) {
	tr := m.tracks[t.key()]
	o.CheckedAt = now
	tr.Observation = o
	if o.Status == "verified" && o.Verified && o.Certificate != nil {
		fp := o.Certificate.FingerprintSHA256
		spki := o.Certificate.SPKISHA256
		if tr.SPKI != "" && spki != "" && tr.SPKI != spki {
			id, _ := platformevents.NewEventID()
			m.event(t, "tls.key-changed", platformevents.Warning, id, now, false)
		} else if tr.Fingerprint != "" && fp != "" && tr.Fingerprint != fp {
			id, _ := platformevents.NewEventID()
			m.event(t, "tls.changed", platformevents.Warning, id, now, false)
		}
		if fp != "" {
			tr.Fingerprint = fp
		}
		if spki != "" {
			tr.SPKI = spki
		}
	}
	if o.Status == "verified" && o.Verified && o.Certificate != nil || o.Status == "untrusted" {
		severity, reason := tlsMonitorSeverity(t, o, now)
		if severity != "" {
			if tr.Incident == "" {
				tr.Incident, _ = platformevents.NewEventID()
				tr.Since = now
			}
			if severity != tr.Severity || reason != tr.Reason {
				m.event(t, "tls.problem", severity, tr.Incident, now, false)
			}
			tr.Severity = severity
			tr.Reason = reason
		} else if tr.Incident != "" {
			m.event(t, "tls.recovered", platformevents.Info, tr.Incident, now, true)
			tr.Incident = ""
			tr.Severity = ""
			tr.Reason = ""
			tr.Since = time.Time{}
		}
	}
	m.tracks[t.key()] = tr
}
func (m *tlsMonitorRuntime) tick(now time.Time) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if !m.available || m.busy || now.Before(m.nextProbe) {
		m.mu.Unlock()
		return
	}
	for _, t := range m.config.Targets {
		if !t.Enabled {
			continue
		}
		tr := m.tracks[t.key()]
		if !tr.Attempt.IsZero() && (now.Before(tr.Attempt) || now.Sub(tr.Attempt) < tlsMonitorInterval) {
			continue
		}
		m.busy = true
		m.nextProbe = now.Add(tlsMonitorSpacing)
		tr.Attempt = now
		m.tracks[t.key()] = tr
		rev := m.config.Revision
		m.mu.Unlock()
		go func(target tlsMonitorTarget) {
			o := m.probe(target)
			m.mu.Lock()
			defer m.mu.Unlock()
			m.busy = false
			if m.available && m.config.Revision == rev {
				m.accept(target, o, time.Now().UTC())
			}
		}(t)
		return
	}
	m.mu.Unlock()
}
func (m *tlsMonitorRuntime) alerts(now time.Time) []healthAlert {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []healthAlert{}
	if !m.available {
		return out
	}
	for _, t := range m.config.Targets {
		tr := m.tracks[t.key()]
		if !t.Enabled || tr.Incident == "" {
			continue
		}
		fresh := "stale"
		if tlsMonitorFresh(tr.Observation, now) {
			fresh = "fresh"
		}
		age := int64(now.Sub(tr.Since) / time.Second)
		if age < 0 {
			age = 0
		}
		out = append(out, healthAlert{ID: "tls:" + t.key(), Component: "tls", Severity: tr.Severity, State: "active", Message: "TLS certificate issue", Since: tr.Since, AgeSeconds: age, Context: map[string]any{"source": "tls-certificate", "target": t.key(), "reason": tr.Reason, "incident_id": tr.Incident, "freshness": fresh, "notification_muted": !t.Notify}})
	}
	return out
}
func registerTLSMonitor(mux *http.ServeMux, auth *authManager) {
	c, e := loadTLSMonitor(tlsMonitorPath)
	coreTLSMonitor = newTLSMonitor(c, e == nil, func(n tlsMonitorConfig) error { return saveTLSMonitor(tlsMonitorPath, n) }, probeTLSMonitor, emitPlatformEvent)
	registerTLSMonitorHandlers(mux, coreTLSMonitor, func(r *http.Request) bool {
		if !auth.authRequired() {
			return true
		}
		u, ok := auth.sessionUser(r)
		return ok && u == "root"
	})
}
func registerTLSMonitorHandlers(mux *http.ServeMux, m *tlsMonitorRuntime, authorize func(*http.Request) bool) {
	mux.HandleFunc("/api/platform/tls-monitor", func(w http.ResponseWriter, r *http.Request) {
		reject := func(code int) { writeAuthJSON(w, code, map[string]string{"error": "TLS_MONITOR_REJECTED"}) }
		if r.URL.RawQuery != "" {
			reject(400)
			return
		}
		if r.Method == http.MethodGet {
			writeAuthJSON(w, 200, m.view(time.Now().UTC()))
			return
		}
		if r.Method != http.MethodPost {
			reject(405)
			return
		}
		if authorize == nil || !authorize(r) || !sameOriginRequest(r) {
			reject(403)
			return
		}
		mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || mt != "application/json" {
			reject(415)
			return
		}
		var c tlsMonitorConfig
		if decodeManagedAlertJSON(r.Body, &c) != nil {
			reject(400)
			return
		}
		if status := m.replace(c); status != 200 {
			reject(status)
			return
		}
		writeAuthJSON(w, 200, m.view(time.Now().UTC()))
	})
}

package main

import (
	"bytes"
	"encoding/json"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"github.com/Fifth-Ace/routerforge/internal/platform/probe"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func tlsTestTarget() tlsMonitorTarget {
	return tlsMonitorTarget{"example.com", 443, true, false, 30, 7}
}
func tlsTestObs(now time.Time, days int, fp string) tlsMonitorObservation {
	return tlsMonitorObservation{Status: "verified", Verified: true, Certificate: &probe.CertificateMetadata{NotAfter: now.Add(time.Duration(days) * 24 * time.Hour), FingerprintSHA256: fp}}
}
func TestTLSMonitorConfig(t *testing.T) {
	c := defaultTLSMonitorConfig()
	c.Targets = append(c.Targets, tlsTestTarget())
	if !c.valid() {
		t.Fatal("valid target rejected")
	}
	for _, h := range []string{"http://example.com", "example.com/path", "localhost", "127.0.0.1", "a.local", "a..com", "-a.com", "a.com:443", "A.com"} {
		n := tlsMonitorClone(c)
		n.Targets[0].Host = h
		if n.valid() {
			t.Fatal("accepted", h)
		}
	}
	n := tlsMonitorClone(c)
	n.Targets = append(n.Targets, n.Targets[0])
	if n.valid() {
		t.Fatal("duplicate")
	}
	n = tlsMonitorClone(c)
	n.Targets[0].Port = 22
	if n.valid() {
		t.Fatal("port")
	}
}
func TestTLSMonitorTransitions(t *testing.T) {
	now := time.Now().UTC()
	target := tlsTestTarget()
	c := defaultTLSMonitorConfig()
	c.Targets = []tlsMonitorTarget{target}
	var events []platformevents.Event
	m := newTLSMonitor(c, true, nil, nil, func(e platformevents.Event) { events = append(events, e) })
	m.accept(target, tlsTestObs(now, 20, "a"), now)
	if len(events) != 1 || events[0].Severity != platformevents.Warning {
		t.Fatal(events)
	}
	id := events[0].IncidentID
	m.accept(target, tlsTestObs(now, 20, "a"), now)
	if len(events) != 1 {
		t.Fatal("duplicate")
	}
	m.accept(target, tlsTestObs(now, 5, "a"), now)
	if len(events) != 2 || events[1].IncidentID != id || events[1].Severity != platformevents.Critical {
		t.Fatal(events)
	}
	m.accept(target, tlsMonitorObservation{Status: "unavailable", ErrorClass: "tcp-timeout"}, now)
	a := m.alerts(now)
	if len(a) != 1 || a[0].Context["freshness"] != "stale" || len(events) != 2 {
		t.Fatal(a, events)
	}
	m.accept(target, tlsTestObs(now, 60, "b"), now)
	if len(events) != 4 || events[2].Type != "tls.changed" || events[3].Type != "tls.recovered" || events[3].IncidentID != id || len(m.alerts(now)) != 0 {
		t.Fatal(events)
	}
}
func TestTLSMonitorTrustAndOptIn(t *testing.T) {
	now := time.Now().UTC()
	target := tlsTestTarget()
	c := defaultTLSMonitorConfig()
	c.Targets = []tlsMonitorTarget{target}
	var events []platformevents.Event
	m := newTLSMonitor(c, true, nil, nil, func(e platformevents.Event) { events = append(events, e) })
	m.accept(target, tlsMonitorObservation{Status: "untrusted", TrustError: "hostname"}, now)
	if len(events) != 1 || events[0].Severity != platformevents.Critical || events[0].Context["notify"] != false {
		t.Fatal(events)
	}
	if a := m.alerts(now); len(a) != 1 || a[0].Context["notification_muted"] != true {
		t.Fatal(a)
	}
}
func TestTLSMonitorDisabledAndRevision(t *testing.T) {
	c := defaultTLSMonitorConfig()
	target := tlsTestTarget()
	target.Enabled = false
	c.Targets = []tlsMonitorTarget{target}
	var reads atomic.Int32
	var saves int
	m := newTLSMonitor(c, true, func(tlsMonitorConfig) error { saves++; return nil }, func(tlsMonitorTarget) tlsMonitorObservation { reads.Add(1); return tlsMonitorObservation{} }, nil)
	m.tick(time.Now())
	if reads.Load() != 0 {
		t.Fatal("disabled probe")
	}
	if m.replace(c) != 200 || saves != 1 || m.replace(c) != 409 || saves != 1 {
		t.Fatal("revision")
	}
}
func TestTLSMonitorSettings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX settings mode")
	}
	p := filepath.Join(t.TempDir(), "tls.json")
	c := defaultTLSMonitorConfig()
	c.Targets = []tlsMonitorTarget{tlsTestTarget()}
	if e := saveTLSMonitor(p, c); e != nil {
		t.Fatal(e)
	}
	got, e := loadTLSMonitor(p)
	if e != nil || !reflect.DeepEqual(c, got) {
		t.Fatal(got, e)
	}
}
func TestTLSMonitorHTTP(t *testing.T) {
	c := defaultTLSMonitorConfig()
	m := newTLSMonitor(c, true, func(tlsMonitorConfig) error { return nil }, nil, nil)
	mux := http.NewServeMux()
	registerTLSMonitorHandlers(mux, m, func(r *http.Request) bool { return r.Header.Get("X-Test-Root") == "yes" })
	body, _ := json.Marshal(c)
	for _, v := range []struct {
		method, origin, auth, ct string
		want                     int
	}{{"GET", "", "", "", 200}, {"POST", "http://foreign.example", "yes", "application/json", 403}, {"POST", "http://router.example", "", "application/json", 403}, {"POST", "http://router.example", "yes", "text/plain", 415}, {"POST", "http://router.example", "yes", "application/json", 200}, {"POST", "http://router.example", "yes", "application/json", 409}} {
		r := httptest.NewRequest(v.method, "http://router.example/api/platform/tls-monitor", bytes.NewReader(body))
		r.Header.Set("Origin", v.origin)
		r.Header.Set("X-Test-Root", v.auth)
		r.Header.Set("Content-Type", v.ct)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != v.want {
			t.Fatal(v, w.Code, w.Body.String())
		}
	}
}

func TestTLSMonitorSpacingAndKeyChange(t *testing.T) {
	now := time.Now().UTC()
	a := tlsTestTarget()
	b := a
	b.Host = "example.net"
	b.Port = 32774
	c := defaultTLSMonitorConfig()
	c.Targets = []tlsMonitorTarget{a, b}
	if !c.valid() {
		t.Fatal("explicit high TLS port rejected")
	}
	probes := make(chan string, 2)
	m := newTLSMonitor(c, true, func(tlsMonitorConfig) error { return nil }, func(target tlsMonitorTarget) tlsMonitorObservation {
		probes <- target.key()
		return tlsTestObs(now, 60, "first")
	}, nil)
	await := func(want string) {
		t.Helper()
		select {
		case got := <-probes:
			if got != want {
				t.Fatal(got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("probe missing")
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			m.mu.Lock()
			busy := m.busy
			m.mu.Unlock()
			if !busy {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("worker busy")
			}
			time.Sleep(time.Millisecond)
		}
	}
	m.tick(now)
	await(a.key())
	m.tick(now.Add(time.Second))
	m.mu.Lock()
	busy := m.busy
	m.mu.Unlock()
	if busy || len(probes) > 0 {
		t.Fatal("spacing violated")
	}
	m.tick(now.Add(tlsMonitorSpacing))
	await(b.key())
	m.tick(now.Add(2 * tlsMonitorSpacing))
	m.mu.Lock()
	busy = m.busy
	m.mu.Unlock()
	if busy || len(probes) > 0 {
		t.Fatal("interval violated")
	}
	n := tlsMonitorClone(c)
	n.Targets[0].Notify = true
	if m.replace(n) != 200 {
		t.Fatal("save")
	}
	m.mu.Lock()
	preserved := m.tracks[a.key()].Fingerprint
	m.mu.Unlock()
	if preserved != "first" {
		t.Fatal("notification change lost baseline")
	}
	var events []platformevents.Event
	m = newTLSMonitor(c, true, nil, nil, func(e platformevents.Event) { events = append(events, e) })
	first := tlsTestObs(now, 60, "a")
	first.Certificate.SPKISHA256 = "key-a"
	m.accept(a, first, now)
	second := tlsTestObs(now, 60, "b")
	second.Certificate.SPKISHA256 = "key-a"
	m.accept(a, second, now)
	third := tlsTestObs(now, 60, "c")
	third.Certificate.SPKISHA256 = "key-b"
	m.accept(a, third, now)
	if len(events) != 2 || events[0].Type != "tls.changed" || events[1].Type != "tls.key-changed" {
		t.Fatal(events)
	}
}

package main

import (
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"testing"
	"time"
)

func TestWave3DNSAlertSource(t *testing.T) {
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	b := []byte(`{"active":true,"revision":"rev","upstreams":[{"id":"a","status":"DOWN","last_checked":"` + stamp + `"}]}`)
	rows, status := parseDNSAlertRows("dns-router", b, now)
	if status != "observed" || len(rows) != 1 || rows[0].Status != "DOWN" {
		t.Fatal(rows, status)
	}
	s := &dnsAlertStore{rows: map[string]dnsAlertEntry{}, status: map[string]string{}}
	var es []platformevents.Event
	emit := func(e platformevents.Event) { es = append(es, e) }
	s.observe("dns-router", rows, status, now, emit)
	s.observe("dns-router", rows, status, now, emit)
	s.observe("dns-router", nil, "unavailable", now, emit)
	a, _ := s.snapshot(now)
	if len(es) != 1 || len(a) != 1 || a[0].Context["freshness"] != "stale" {
		t.Fatal(es, a)
	}
	rows[0].Status = "UP"
	s.observe("dns-router", rows, status, now, emit)
	if len(es) != 1 {
		t.Fatal("same evidence must not recover")
	}
	rows[0].At = now.Add(time.Second)
	s.observe("dns-router", rows, status, now.Add(time.Second), emit)
	if len(es) != 2 || es[0].IncidentID != es[1].IncidentID || !es[1].Recovery {
		t.Fatal(es)
	}
	_, status = parseDNSAlertRows("dns-router", []byte(`{"active":false}`), now)
	if status != "inactive" {
		t.Fatal(status)
	}
	rows, _ = parseDNSAlertRows("dns-router", b, now.Add(5*time.Minute))
	if rows[0].Status != "UNKNOWN" {
		t.Fatal(rows)
	}
}

func TestWave3DNSAppliedEvidence(t *testing.T) {
	now := time.Now().UTC()
	b := []byte(`{"revision":"a"}`)
	g := dnsAppliedEvidence{}
	rows := []dnsAlertRow{{Status: "DOWN", At: now}}
	if g.filter(b, rows, "observed", now)[0].Status != "UNKNOWN" {
		t.Fatal("pre-observation sample accepted")
	}
	rows[0].Status = "DOWN"
	rows[0].At = now.Add(time.Second)
	if g.filter(b, rows, "observed", now.Add(time.Second))[0].Status != "DOWN" {
		t.Fatal("new evidence rejected")
	}
	g.filter(nil, nil, "inactive", now.Add(2*time.Second))
	if g.filter(b, rows, "observed", now.Add(3*time.Second))[0].Status != "UNKNOWN" {
		t.Fatal("pre-resume sample accepted")
	}
}

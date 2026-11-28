package main

import (
	"errors"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const autoTestIncident = "12345678-1234-4234-8234-123456789abc"

func autoTestRows(fresh string) []healthAlert {
	return []healthAlert{{Component: "dns", Severity: platformevents.Critical, State: "active", Context: map[string]any{"freshness": fresh, "incident_id": autoTestIncident, "source": "dns-upstream"}}}
}
func autoTestRuntime() *automationRuntime {
	return newAutomation(automationDefault(), true, func(automationState) error { return nil }, func(time.Time) []healthAlert { return autoTestRows("fresh") }, nil)
}
func autoCreate(t *testing.T, a *automationRuntime, now time.Time, action, trigger string) string {
	t.Helper()
	if a.change(automationInput{Revision: a.state.Revision, Operation: "create", Source: "dns", Action: action, Trigger: trigger, Minutes: 5}, now) != 200 {
		t.Fatal("create")
	}
	r := a.state.Rules[len(a.state.Rules)-1]
	if r.Enabled {
		t.Fatal("default enabled")
	}
	return r.ID
}
func autoEnable(t *testing.T, a *automationRuntime, id string, now time.Time) {
	t.Helper()
	p, n := a.preview(automationInput{ID: id, Revision: a.state.Revision}, now)
	if n != 200 || p["executed"] != false {
		t.Fatal("preview")
	}
	if a.change(automationInput{Operation: "enable", ID: id, Revision: a.state.Revision, Preview: p["preview"].(string)}, now) != 200 {
		t.Fatal("enable")
	}
}
func TestAutomationDefaultAndPreview(t *testing.T) {
	a := autoTestRuntime()
	now := time.Now()
	id := autoCreate(t, a, now, "inspect", "interval")
	a.tick(now.Add(time.Hour))
	if len(a.state.Journal) != 0 {
		t.Fatal("disabled executed")
	}
	if a.change(automationInput{Revision: a.state.Revision, ID: id, Operation: "enable"}, now) != 409 {
		t.Fatal("enable without preview")
	}
	autoEnable(t, a, id, now)
	a.tick(now.Add(4 * time.Minute))
	if len(a.state.Journal) != 0 {
		t.Fatal("early execution")
	}
	a.tick(now.Add(5 * time.Minute))
	if len(a.state.Journal) != 1 {
		t.Fatal("missing execution")
	}
	a.tick(now.Add(5 * time.Minute))
	if len(a.state.Journal) != 1 {
		t.Fatal("duplicate execution")
	}
}
func TestAutomationCriticalFreshnessAndSaveFirst(t *testing.T) {
	a := autoTestRuntime()
	now := time.Now()
	id := autoCreate(t, a, now, "notify", "critical")
	autoEnable(t, a, id, now)
	sent := 0
	a.emit = func(e platformevents.Event) {
		sent++
		if len(a.state.Journal) != 1 || e.IncidentID != autoTestIncident || e.Type != "automation.notification" {
			t.Fatal("bad event")
		}
	}
	a.snapshot = func(time.Time) []healthAlert { return autoTestRows("stale") }
	a.tick(now.Add(5 * time.Minute))
	if sent != 0 || len(a.state.Journal) != 0 {
		t.Fatal("stale evidence")
	}
	a.snapshot = func(time.Time) []healthAlert { return autoTestRows("fresh") }
	a.tick(now.Add(6 * time.Minute))
	if sent != 1 {
		t.Fatal("no notification requested")
	}
	a.save = func(automationState) error { return errors.New("disk") }
	a.tick(now.Add(12 * time.Minute))
	if sent != 1 || a.available {
		t.Fatal("failed persistence must prevent execution")
	}
}
func TestAutomationValidationAndRevision(t *testing.T) {
	a := autoTestRuntime()
	now := time.Now()
	for _, in := range []automationInput{{Revision: 1, Operation: "create", Source: "antiscan-manager", Action: "inspect", Trigger: "interval", Minutes: 5}, {Revision: 1, Operation: "create", Source: "dns", Action: "restart", Trigger: "critical", Minutes: 5}, {Revision: 1, Operation: "create", Source: "dns", Action: "notify", Trigger: "interval", Minutes: 5}, {Revision: 1, Operation: "create", Source: "dns", Action: "inspect", Trigger: "interval", Minutes: 1}} {
		if a.change(in, now) != 400 {
			t.Fatal("accepted invalid rule")
		}
	}
	id := autoCreate(t, a, now, "inspect", "interval")
	p, _ := a.preview(automationInput{Revision: a.state.Revision, ID: id}, now)
	if a.change(automationInput{Revision: a.state.Revision, ID: id, Operation: "enable", Preview: p["preview"].(string)}, now.Add(6*time.Minute)) != 409 {
		t.Fatal("expired preview")
	}
	autoEnable(t, a, id, now)
	if a.change(automationInput{Revision: a.state.Revision, ID: id, Operation: "delete"}, now) != 409 {
		t.Fatal("delete enabled")
	}
	if a.change(automationInput{Revision: 1, ID: id, Operation: "disable"}, now) != 409 {
		t.Fatal("stale revision")
	}
	if a.change(automationInput{Revision: a.state.Revision, ID: id, Operation: "disable"}, now) != 200 || a.change(automationInput{Revision: a.state.Revision, ID: id, Operation: "delete"}, now) != 200 {
		t.Fatal("disable/delete")
	}
}
func TestAutomationHTTP(t *testing.T) {
	a := autoTestRuntime()
	mux := http.NewServeMux()
	registerAutomationHandlers(mux, a, func(r *http.Request) bool { return r.Header.Get("X-Test-Root") == "yes" })
	for _, v := range []struct {
		method, path, body, root, origin, ct string
		want                                 int
	}{{"GET", "/api/platform/automation", "", "", "", "", 200}, {"POST", "/api/platform/automation", `{"revision":1}`, "", "", "application/json", 403}, {"POST", "/api/platform/automation", `{"revision":1}`, "yes", "https://other.invalid", "application/json", 403}, {"POST", "/api/platform/automation", `{"revision":1}`, "yes", "", "text/plain", 415}, {"POST", "/api/platform/automation", `{"revision":1,"shell":"x"}`, "yes", "", "application/json", 400}, {"GET", "/api/platform/automation/preview", "", "yes", "", "", 405}} {
		req := httptest.NewRequest(v.method, "http://router.local"+v.path, strings.NewReader(v.body))
		req.Header.Set("X-Test-Root", v.root)
		if v.origin != "" {
			req.Header.Set("Origin", v.origin)
		}
		req.Header.Set("Content-Type", v.ct)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != v.want {
			t.Fatalf("%s %s: %d wanted %d", v.method, v.path, w.Code, v.want)
		}
	}
}

func TestAutomationPersistenceAndBounds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	path := filepath.Join(t.TempDir(), "automation.json")
	a := autoTestRuntime()
	a.save = func(s automationState) error { return saveAutomation(path, s) }
	now := time.Now().UTC()
	id := autoCreate(t, a, now, "inspect", "interval")
	autoEnable(t, a, id, now)
	for i := 1; i <= 60; i++ {
		a.tick(now.Add(time.Duration(i*5) * time.Minute))
	}
	state, e := loadAutomation(path)
	if e != nil || len(state.Journal) != automationJournalLimit || !state.Rules[0].Enabled {
		t.Fatalf("restore: %v", e)
	}
	resumed := newAutomation(state, true, a.save, a.snapshot, nil)
	resumed.tick(now.Add(300 * time.Minute))
	if !resumed.state.Journal[0].At.Equal(state.Journal[0].At) {
		t.Fatal("duplicate after restore")
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("state permission")
	}
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = loadAutomation(path); e == nil {
		t.Fatal("insecure state accepted")
	}
}
func TestAutomationDNSModuleHealthExcluded(t *testing.T) {
	rows := autoTestRows("fresh")
	delete(rows[0].Context, "source")
	if len(automationMatches(rows, "dns")) != 0 {
		t.Fatal("DNS module health must not bypass module source mute")
	}
}

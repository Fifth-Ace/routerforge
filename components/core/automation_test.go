package main

import (
	"errors"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	so "github.com/Fifth-Ace/routerforge/internal/platform/serviceobserve"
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

func recoveryTestRuntime() (*automationRuntime, *so.RecoveryObservation, *int) {
	a := autoTestRuntime()
	o := &so.RecoveryObservation{ID: "S51nfqws2", State: "running", Pin: strings.Repeat("a", 64)}
	calls := new(int)
	a.recovery = &automationRecovery{probe: func(string) so.RecoveryObservation { return *o }, run: func(string, string) string { *calls++; return "restart-verified" }, evidence: map[string]recoveryEvidence{}}
	return a, o, calls
}
func recoveryCreate(t *testing.T, a *automationRuntime, now time.Time) string {
	t.Helper()
	if a.change(automationInput{Operation: "create", Revision: a.state.Revision, Source: "S51nfqws2", Trigger: "service-down", Action: "restart", Minutes: 30}, now) != 200 {
		t.Fatal("create restart")
	}
	return a.state.Rules[0].ID
}
func recoveryStepTest(a *automationRuntime, now time.Time) {
	a.recovery.busy = true
	a.recoveryStep(now, a.state.Rules[0], a.state.Revision)
}
func TestAutomationRecoveryAuthorizationOneShot(t *testing.T) {
	a, o, calls := recoveryTestRuntime()
	now := time.Now().UTC()
	id := recoveryCreate(t, a, now)
	if a.change(automationInput{Operation: "enable", ID: id, Revision: a.state.Revision}, now) != 409 {
		t.Fatal("enabled without dry-run")
	}
	o.State = "stopped"
	p, n := a.preview(automationInput{ID: id, Revision: a.state.Revision}, now)
	if n != 200 || p["can_enable"] != false || p["preview"] != "" {
		t.Fatal("stopped service arm")
	}
	o.State = "running"
	p, n = a.preview(automationInput{ID: id, Revision: a.state.Revision}, now)
	if n != 200 || p["can_enable"] != true || p["executed"] != false {
		t.Fatal("running preview")
	}
	o.Pin = strings.Repeat("b", 64)
	if a.change(automationInput{Operation: "enable", ID: id, Revision: a.state.Revision, Preview: p["preview"].(string)}, now) != 409 {
		t.Fatal("changed pin accepted")
	}
	autoEnable(t, a, id, now)
	o.State = "stopped"
	due := now.Add(30 * time.Minute)
	recoveryStepTest(a, due.Add(-time.Second))
	if *calls != 0 || len(a.recovery.evidence) != 0 {
		t.Fatal("early attempt")
	}
	recoveryStepTest(a, due)
	if *calls != 0 {
		t.Fatal("one observation triggered")
	}
	o.State = "unknown"
	recoveryStepTest(a, due.Add(30*time.Second))
	o.State = "stopped"
	recoveryStepTest(a, due.Add(time.Minute))
	if *calls != 0 {
		t.Fatal("unknown counted")
	}
	a.recovery.run = func(id, pin string) string {
		a.mu.Lock()
		defer a.mu.Unlock()
		*calls++
		if a.state.Rules[0].Enabled || a.state.Journal[0].Status != "restart-reserved" || a.recovery.reserved == "" || pin != o.Pin {
			t.Fatal("not reserved before action")
		}
		return "restart-verified"
	}
	recoveryStepTest(a, due.Add(90*time.Second))
	if *calls != 1 || a.state.Rules[0].Enabled || a.state.Journal[0].Status != "restart-verified" {
		t.Fatal("one-shot result")
	}
	recoveryStepTest(a, due.Add(time.Hour))
	if *calls != 1 {
		t.Fatal("automatic repeat")
	}
}
func TestAutomationRecoveryDiskFailureAndDisarm(t *testing.T) {
	a, o, calls := recoveryTestRuntime()
	now := time.Now().UTC()
	id := recoveryCreate(t, a, now)
	autoEnable(t, a, id, now)
	o.State = "stopped"
	due := now.Add(30 * time.Minute)
	recoveryStepTest(a, due)
	state := automationClone(a.state)
	a.save = func(automationState) error { return errors.New("disk") }
	recoveryStepTest(a, due.Add(30*time.Second))
	if *calls != 0 || a.available {
		t.Fatal("ran without durable reservation")
	}
	resumed := newAutomation(state, true, func(automationState) error { return nil }, a.snapshot, nil)
	resumed.configureRecovery("1~dev.r1.test")
	if resumed.state.Rules[0].Enabled || resumed.state.Rules[0].Pin != "" || resumed.state.Revision != state.Revision+1 {
		t.Fatal("restart authorization survived Core restart")
	}
}
func TestAutomationRecoveryAmbiguousAndRevision(t *testing.T) {
	a, o, calls := recoveryTestRuntime()
	now := time.Now().UTC()
	id := recoveryCreate(t, a, now)
	autoEnable(t, a, id, now)
	o.State = "stopped"
	due := now.Add(30 * time.Minute)
	recoveryStepTest(a, due)
	a.recoveryStep(due.Add(30*time.Second), a.state.Rules[0], a.state.Revision-1)
	if *calls != 0 {
		t.Fatal("stale revision executed")
	}
	a.recovery.run = func(string, string) string { *calls++; return "restart-unverified" }
	recoveryStepTest(a, due.Add(time.Minute))
	if *calls != 1 || a.state.Rules[0].Enabled || a.state.Journal[0].Status != "restart-unverified" {
		t.Fatal("uncertain action was not disarmed")
	}
}
func TestAutomationRecoveryTargetLimits(t *testing.T) {
	a, _, _ := recoveryTestRuntime()
	now := time.Now()
	for _, s := range []string{"S90routerforge", "S99awg-manager", "S51nfqws2/../x", "S99dropbear", "dns-router"} {
		if a.change(automationInput{Operation: "create", Revision: 1, Trigger: "service-down", Source: s, Action: "restart", Minutes: 30}, now) != 400 {
			t.Fatalf("allowed %s", s)
		}
	}
	if a.change(automationInput{Operation: "create", Revision: 1, Trigger: "service-down", Source: "S51nfqws2", Action: "restart", Minutes: 5}, now) != 400 {
		t.Fatal("short interval")
	}
}

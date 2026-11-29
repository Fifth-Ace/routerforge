package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	so "github.com/Fifth-Ace/routerforge/internal/platform/serviceobserve"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

// F09 uses the existing device observer cadence, not cron or another watchdog.
const automationPath = "/opt/etc/routerforge/automation.json"
const automationLimit = 8
const automationJournalLimit = 48
const automationFileLimit = 32 << 10

type automationRule struct {
	ID      string    `json:"id"`
	Enabled bool      `json:"enabled"`
	Trigger string    `json:"trigger"`
	Source  string    `json:"source"`
	Action  string    `json:"action"`
	Minutes int       `json:"minutes"`
	LastRun time.Time `json:"last_run"`
	NextDue time.Time `json:"next_due"`
	Pin     string    `json:"service_pin,omitempty"`
}
type automationExecution struct {
	ID            string    `json:"id"`
	At            time.Time `json:"at"`
	Source        string    `json:"source"`
	Action        string    `json:"action"`
	Status        string    `json:"status"`
	FreshCritical int       `json:"fresh_critical"`
}
type automationState struct {
	SchemaVersion int                   `json:"schema_version"`
	Revision      int64                 `json:"revision"`
	Rules         []automationRule      `json:"rules"`
	Journal       []automationExecution `json:"journal"`
}
type automationInput struct {
	Revision  int64  `json:"revision"`
	Operation string `json:"operation"`
	ID        string `json:"id"`
	Trigger   string `json:"trigger"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Minutes   int    `json:"minutes"`
	Preview   string `json:"preview"`
}
type automationPreview struct {
	ID       string
	Revision int64
	Token    string
	Expires  time.Time
	Pin      string
}
type automationRuntime struct {
	mu        sync.Mutex
	state     automationState
	available bool
	previews  map[string]automationPreview
	save      func(automationState) error
	snapshot  func(time.Time) []healthAlert
	emit      func(platformevents.Event)
	recovery  *automationRecovery
}

var coreAutomation *automationRuntime

func automationDefault() automationState {
	return automationState{SchemaVersion: 1, Revision: 1, Rules: []automationRule{}, Journal: []automationExecution{}}
}
func automationSource(s string) bool {
	switch s {
	case "cpu", "ram", "storage", "thermal", "dns", "dns-router":
		return true
	}
	return false
}
func (r automationRule) valid() bool {
	if r.Action == "restart" {
		return incidentHistoryID.MatchString(r.ID) && so.RecoveryIntegration(r.Source) != "" && r.Trigger == "service-down" && r.Minutes >= 30 && r.Minutes <= 1440 && ((r.Enabled && so.RecoveryPinOK(r.Pin)) || (!r.Enabled && r.Pin == ""))
	}
	if r.Pin != "" {
		return false
	}
	return incidentHistoryID.MatchString(r.ID) && automationSource(r.Source) && r.Minutes >= 5 && r.Minutes <= 1440 && (r.Trigger == "interval" || r.Trigger == "critical") && (r.Action == "inspect" || r.Action == "notify" && r.Trigger == "critical")
}
func automationValid(s automationState) bool {
	if s.SchemaVersion != 1 || s.Revision < 1 || s.Revision >= 1<<53-1 || s.Rules == nil || s.Journal == nil || len(s.Rules) > automationLimit || len(s.Journal) > automationJournalLimit {
		return false
	}
	seen := map[string]bool{}
	combos := map[[3]string]bool{}
	for _, r := range s.Rules {
		k := [3]string{r.Trigger, r.Source, r.Action}
		if !r.valid() || (r.Enabled && r.NextDue.IsZero()) || seen[r.ID] || combos[k] {
			return false
		}
		seen[r.ID] = true
		combos[k] = true
	}
	for _, j := range s.Journal {
		if j.Action == "restart" {
			if !incidentHistoryID.MatchString(j.ID) || j.At.IsZero() || so.RecoveryIntegration(j.Source) == "" || j.FreshCritical != 0 {
				return false
			}
			switch j.Status {
			case "restart-reserved", "restart-verified", "restart-rejected", "restart-unverified":
				continue
			default:
				return false
			}
		}
		if !incidentHistoryID.MatchString(j.ID) || j.At.IsZero() || !automationSource(j.Source) || (j.Action != "inspect" && j.Action != "notify") || (j.Status != "observed" && j.Status != "notification-requested") || j.FreshCritical < 0 || j.FreshCritical > 1024 {
			return false
		}
	}
	return true
}
func automationClone(s automationState) automationState {
	s.Rules = append([]automationRule{}, s.Rules...)
	s.Journal = append([]automationExecution{}, s.Journal...)
	return s
}
func automationSafe(path string) (os.FileInfo, error) {
	d, e := os.Lstat(filepath.Dir(path))
	if e != nil || !d.IsDir() || d.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe automation directory")
	}
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > automationFileLimit {
		return nil, errors.New("unsafe automation state")
	}
	return st, nil
}
func loadAutomation(path string) (automationState, error) {
	s := automationDefault()
	st, e := automationSafe(path)
	if e != nil || st == nil {
		return s, e
	}
	f, e := os.Open(path)
	if e != nil {
		return s, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(st, actual) {
		return s, errors.New("automation state identity")
	}
	// Use the same strict decoder as F03 with a separate bounded journal limit.
	var next automationState
	if e = decodeAutomationState(f, &next); e != nil || !automationValid(next) {
		return s, errors.New("invalid automation state")
	}
	return next, nil
}
func decodeAutomationState(r io.Reader, s *automationState) error {
	b, e := io.ReadAll(io.LimitReader(r, automationFileLimit+1))
	if e != nil || len(b) > automationFileLimit {
		return errors.New("automation state limit")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(s); e != nil {
		return e
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing automation state")
	}
	return nil
}
func saveAutomation(path string, s automationState) error {
	if !automationValid(s) {
		return errors.New("invalid automation state")
	}
	if _, e := automationSafe(path); e != nil {
		return e
	}
	b, e := json.Marshal(s)
	if e != nil || len(b)+1 > automationFileLimit {
		return errors.New("automation state limit")
	}
	return safety.WriteFileAtomic(path, append(b, '\n'), 0600)
}
func newAutomation(s automationState, available bool, save func(automationState) error, snapshot func(time.Time) []healthAlert, emit func(platformevents.Event)) *automationRuntime {
	return &automationRuntime{state: s, available: available, previews: map[string]automationPreview{}, save: save, snapshot: snapshot, emit: emit}
}
func (a *automationRuntime) view() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]any{"available": a.available, "state": automationClone(a.state), "max_rules": automationLimit, "restart_available": a.recoveryAvailable(), "restart_in_flight": a.recoveryAvailable() && a.recovery.reserved != ""}
}
func automationMatches(rows []healthAlert, source string) []string {
	// Only fresh evidence with a validated incident ID; no raw messages/targets.
	ids := map[string]bool{}
	for _, r := range rows {
		if r.Component != source || r.Severity != platformevents.Critical || r.State != "active" || r.Context["freshness"] != "fresh" {
			continue
		}
		// DNS module-health alerts have their own F03 source mute policy.
		// Automation DNS sources are upstream observations only.
		if (source == "dns" || source == "dns-router") && r.Context["source"] != "dns-upstream" {
			continue
		}
		id, _ := r.Context["incident_id"].(string)
		if incidentHistoryID.MatchString(id) {
			ids[id] = true
		}
	}
	out := []string{}
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
func (a *automationRuntime) preview(in automationInput, now time.Time) (map[string]any, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.available {
		return nil, 503
	}
	if in.Revision != a.state.Revision {
		return nil, 409
	}
	for _, r := range a.state.Rules {
		if r.ID != in.ID {
			continue
		}
		if r.Action == "restart" {
			if !a.recoveryAvailable() || a.recovery.reserved != "" {
				return nil, 503
			}
			o := a.recovery.probe(r.Source)
			token, e := platformevents.NewEventID()
			if e != nil {
				return nil, 500
			}
			canEnable := o.ID == r.Source && o.State == "running" && so.RecoveryPinOK(o.Pin) && !r.Enabled
			if canEnable {
				a.previews[r.ID] = automationPreview{ID: r.ID, Revision: in.Revision, Token: token, Expires: now.Add(5 * time.Minute), Pin: o.Pin}
			} else {
				delete(a.previews, r.ID)
				token = ""
			}
			return map[string]any{"preview": token, "action": r.Action, "source": r.Source, "trigger": r.Trigger, "minutes": r.Minutes, "fresh_critical": 0, "would_run": false, "can_enable": canEnable, "service_state": o.State, "external_delivery_possible": false, "executed": false}, 200
		}
		token, e := platformevents.NewEventID()
		if e != nil {
			return nil, 500
		}
		ids := automationMatches(a.snapshot(now), r.Source)
		a.previews[r.ID] = automationPreview{ID: r.ID, Revision: in.Revision, Token: token, Expires: now.Add(5 * time.Minute)}
		return map[string]any{"preview": token, "action": r.Action, "source": r.Source, "trigger": r.Trigger, "minutes": r.Minutes, "fresh_critical": len(ids), "would_run": r.Trigger == "interval" || len(ids) > 0, "external_delivery_possible": r.Action == "notify" && len(ids) > 0, "executed": false}, 200
	}
	return nil, 404
}
func (a *automationRuntime) change(in automationInput, now time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.available {
		return 503
	}
	if in.Revision != a.state.Revision {
		return 409
	}
	if a.recoveryAvailable() && a.recovery.reserved != "" {
		return 409
	}
	if (in.Operation == "create" || in.Operation == "edit") && in.Action == "restart" && so.RecoveryIntegration(in.Source) != "" && !a.recoveryAvailable() {
		return 503
	}
	n := automationClone(a.state)
	idx := -1
	for i, r := range n.Rules {
		if r.ID == in.ID {
			idx = i
			break
		}
	}
	switch in.Operation {
	case "create":
		if in.ID != "" || len(n.Rules) >= automationLimit {
			return 400
		}
		id, e := platformevents.NewEventID()
		if e != nil {
			return 500
		}
		r := automationRule{ID: id, Trigger: in.Trigger, Source: in.Source, Action: in.Action, Minutes: in.Minutes}
		n.Rules = append(n.Rules, r)
	case "edit":
		if idx < 0 {
			return 404
		}
		if n.Rules[idx].Enabled {
			return 409
		}
		n.Rules[idx] = automationRule{ID: in.ID, Trigger: in.Trigger, Source: in.Source, Action: in.Action, Minutes: in.Minutes, LastRun: n.Rules[idx].LastRun}
	case "enable":
		if idx < 0 {
			return 404
		}
		r := &n.Rules[idx]
		p, ok := a.previews[in.ID]
		if r.Enabled || !ok || p.Revision != in.Revision || p.Token != in.Preview || !now.Before(p.Expires) {
			return 409
		}
		if r.Action == "restart" {
			if !a.recoveryAvailable() || !so.RecoveryPinOK(p.Pin) {
				return 409
			}
			o := a.recovery.probe(r.Source)
			if o.ID != r.Source || o.State != "running" || o.Pin != p.Pin {
				return 409
			}
			r.Pin = p.Pin
			delete(a.recovery.evidence, r.ID)
		}
		r.Enabled = true
		r.NextDue = now.UTC().Add(time.Duration(r.Minutes) * time.Minute) // no immediate execution on enable
	case "disable":
		if idx < 0 {
			return 404
		}
		n.Rules[idx].Enabled = false
		n.Rules[idx].Pin = ""
		n.Rules[idx].NextDue = time.Time{}
	case "delete":
		if idx < 0 {
			return 404
		}
		if n.Rules[idx].Enabled {
			return 409
		}
		n.Rules = append(n.Rules[:idx], n.Rules[idx+1:]...)
	default:
		return 400
	}
	n.Revision++
	if !automationValid(n) {
		return 400
	}
	if a.save(n) != nil {
		return 500
	}
	a.state = n
	a.previews = map[string]automationPreview{}
	if a.recoveryAvailable() {
		delete(a.recovery.evidence, in.ID)
	}
	return 200
}
func (a *automationRuntime) tick(now time.Time) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.available {
		return
	}
	a.scheduleRecoveryLocked(now)
	n := automationClone(a.state)
	var rows []healthAlert
	read := false
	for i := range n.Rules {
		r := &n.Rules[i]
		if r.Action == "restart" || !r.Enabled || r.NextDue.IsZero() || now.Before(r.NextDue) {
			continue
		}
		if !read {
			rows = a.snapshot(now)
			read = true
		}
		ids := automationMatches(rows, r.Source)
		if r.Trigger == "critical" && len(ids) == 0 {
			continue
		}
		r.LastRun = now.UTC()
		r.NextDue = now.UTC().Add(time.Duration(r.Minutes) * time.Minute)
		j := automationExecution{r.ID, now.UTC(), r.Source, r.Action, "observed", len(ids)}
		if r.Action == "notify" {
			j.Status = "notification-requested"
		}
		n.Journal = append([]automationExecution{j}, n.Journal...)
		if len(n.Journal) > automationJournalLimit {
			n.Journal = n.Journal[:automationJournalLimit]
		}
		if a.save(n) != nil {
			a.available = false
			return
		}
		a.state = automationClone(n)
		// Commit the execution budget before any external notification. F03 retains
		// its own channel opt-in, source mute, critical-only, queue and rate limits.
		if r.Action == "notify" && len(ids) > 0 && a.emit != nil {
			a.emit(platformevents.Event{Time: now.UTC(), Component: r.Source, Type: "automation.notification", Severity: platformevents.Critical, Message: "automation.notification", ObjectID: r.ID, IncidentID: ids[0]})
		}
		return // at most one rule per existing observer tick
	}
}
func registerAutomation(mux *http.ServeMux, auth *authManager) {
	s, e := loadAutomation(automationPath)
	coreAutomation = newAutomation(s, e == nil, func(s automationState) error { return saveAutomation(automationPath, s) }, func(now time.Time) []healthAlert { rows, _ := snapshotUnifiedHealth(now); return rows }, emitPlatformEvent)
	coreAutomation.configureRecovery(version)
	registerAutomationHandlers(mux, coreAutomation, func(r *http.Request) bool {
		if !auth.authRequired() {
			return true
		}
		u, ok := auth.sessionUser(r)
		return ok && u == "root"
	})
}
func registerAutomationHandlers(mux *http.ServeMux, a *automationRuntime, authorize func(*http.Request) bool) {
	reject := func(w http.ResponseWriter, status int) {
		writeAuthJSON(w, status, map[string]string{"error": "AUTOMATION_REJECTED"})
	}
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost {
			reject(w, 405)
			return false
		}
		if authorize == nil || !authorize(r) || !sameOriginRequest(r) {
			reject(w, 403)
			return false
		}
		mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || mt != "application/json" {
			reject(w, 415)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/platform/automation", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeAuthJSON(w, 200, a.view())
			return
		}
		if !allowed(w, r) {
			return
		}
		var in automationInput
		if decodeManagedAlertJSON(r.Body, &in) != nil {
			reject(w, 400)
			return
		}
		status := a.change(in, time.Now().UTC())
		if status != 200 {
			reject(w, status)
			return
		}
		writeAuthJSON(w, 200, a.view())
	})
	mux.HandleFunc("/api/platform/automation/preview", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		var in automationInput
		if decodeManagedAlertJSON(r.Body, &in) != nil {
			reject(w, 400)
			return
		}
		p, status := a.preview(in, time.Now().UTC())
		if status != 200 {
			reject(w, status)
			return
		}
		writeAuthJSON(w, 200, p)
	})
}

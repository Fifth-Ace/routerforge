package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	so "github.com/Fifth-Ace/routerforge/internal/platform/serviceobserve"
)

type recoveryEvidence struct {
	at      time.Time
	stopped bool
}
type automationRecovery struct {
	probe    func(string) so.RecoveryObservation
	run      func(string, string) string
	evidence map[string]recoveryEvidence
	busy     bool
	reserved string
}

func (a *automationRuntime) recoveryAvailable() bool {
	return a.recovery != nil && a.recovery.probe != nil && a.recovery.run != nil
}
func recoveryClient(id, pin string) (so.RecoveryObservation, string) {
	unknown := so.RecoveryObservation{ID: id, State: "unknown"}
	if so.RecoveryIntegration(id) == "" {
		return unknown, "restart-rejected"
	}
	socket, ok := activeModuleSocket("admin")
	if !ok {
		return unknown, "restart-unverified"
	}
	st, e := os.Lstat(socket)
	if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm()&0077 != 0 {
		return unknown, "restart-unverified"
	}
	tr := moduleTransport(socket)
	defer tr.CloseIdleConnections()
	method, path, timeout := http.MethodGet, so.RecoveryPath+"?"+url.Values{"id": []string{id}}.Encode(), 3*time.Second
	var body io.Reader
	if pin != "" {
		if !so.RecoveryPinOK(pin) {
			return unknown, "restart-rejected"
		}
		method, path, timeout = http.MethodPost, so.RecoveryPath, 30*time.Second
		b, _ := json.Marshal(so.RecoveryRequest{ID: id, ConfirmID: id, Pin: pin})
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, method, "http://unix"+path, body)
	if e != nil {
		return unknown, "restart-unverified"
	}
	req.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, e := c.Do(req)
	if e != nil {
		return unknown, "restart-unverified"
	}
	defer resp.Body.Close()
	if resp.StatusCode == 400 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 409 || resp.StatusCode == 503 {
		return unknown, "restart-rejected"
	}
	if resp.StatusCode != 200 {
		return unknown, "restart-unverified"
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, (128<<10)+1))
	if e != nil || len(b) > 128<<10 {
		return unknown, "restart-unverified"
	}
	if pin == "" {
		var o so.RecoveryObservation
		if json.Unmarshal(b, &o) != nil || o.ID != id || !so.RecoveryPinOK(o.Pin) || (o.State != "running" && o.State != "stopped") {
			return unknown, "restart-unverified"
		}
		return o, ""
	}
	var out struct {
		OK           bool   `json:"ok"`
		ID           string `json:"id"`
		Action       string `json:"action"`
		ExistsAfter  bool   `json:"exists_after"`
		ServiceAfter struct {
			Running       bool   `json:"running"`
			RunningSource string `json:"running_source"`
		} `json:"service_after"`
		Transaction struct {
			State string `json:"state"`
		} `json:"transaction"`
	}
	if json.Unmarshal(b, &out) == nil && out.OK && out.ID == id && out.Action == "restart" && out.ExistsAfter && out.ServiceAfter.Running && out.ServiceAfter.RunningSource == "automation-executable-identity" && out.Transaction.State == "committed" {
		return unknown, "restart-verified"
	}
	return unknown, "restart-unverified"
}
func (a *automationRuntime) configureRecovery(version string) {
	// No persisted restart authorization survives a Core restart/update. Commit
	// the disarm, or fail closed for all automation if the file cannot be saved.
	n := automationClone(a.state)
	changed := false
	for i := range n.Rules {
		r := &n.Rules[i]
		if r.Action == "restart" && r.Enabled {
			r.Enabled = false
			r.NextDue = time.Time{}
			r.Pin = ""
			changed = true
		}
	}
	if changed && a.available {
		n.Revision++
		if !automationValid(n) || a.save(n) != nil {
			a.available = false
		} else {
			a.state = n
		}
	}
	if so.RecoveryPlatform(runtime.GOOS, runtime.GOARCH, version) && a.available {
		a.recovery = &automationRecovery{probe: func(id string) so.RecoveryObservation { o, _ := recoveryClient(id, ""); return o }, run: func(id, pin string) string { _, s := recoveryClient(id, pin); return s }, evidence: map[string]recoveryEvidence{}}
	}
}
func (a *automationRuntime) scheduleRecoveryLocked(now time.Time) {
	if !a.recoveryAvailable() || a.recovery.busy {
		return
	}
	// Clean observations for deleted/disarmed rules; bounded by configured rules.
	eligible := map[string]bool{}
	for _, r := range a.state.Rules {
		if r.Enabled && r.Action == "restart" {
			eligible[r.ID] = true
		}
	}
	for id := range a.recovery.evidence {
		if !eligible[id] {
			delete(a.recovery.evidence, id)
		}
	}
	var picked automationRule
	var oldest time.Time
	for _, r := range a.state.Rules {
		if !eligible[r.ID] || now.Before(r.NextDue) {
			continue
		}
		prev := a.recovery.evidence[r.ID]
		if !prev.at.IsZero() && now.Sub(prev.at) < 30*time.Second {
			continue
		}
		if picked.ID == "" || prev.at.Before(oldest) {
			picked = r
			oldest = prev.at
		}
	}
	if picked.ID != "" {
		rev := a.state.Revision
		a.recovery.busy = true
		go a.recoveryStep(now, picked, rev)
	}
}
func (a *automationRuntime) recoveryStep(now time.Time, rule automationRule, rev int64) {
	o := a.recovery.probe(rule.Source)
	a.mu.Lock()
	defer func() { a.recovery.busy = false; a.recovery.reserved = ""; a.mu.Unlock() }()
	if !a.available || a.state.Revision != rev {
		return
	}
	idx := -1
	for i, r := range a.state.Rules {
		if r.ID == rule.ID && r.Enabled && r.Action == "restart" && r.Pin == rule.Pin && !now.Before(r.NextDue) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	prev := a.recovery.evidence[rule.ID]
	stopped := o.ID == rule.Source && o.State == "stopped" && o.Pin == rule.Pin
	a.recovery.evidence[rule.ID] = recoveryEvidence{now, stopped}
	if !stopped || !prev.stopped || now.Sub(prev.at) < 30*time.Second || now.Sub(prev.at) > 2*time.Minute {
		return
	}
	n := automationClone(a.state)
	r := &n.Rules[idx]
	r.Enabled = false
	r.NextDue = time.Time{}
	r.LastRun = now.UTC()
	r.Pin = ""
	n.Revision++
	j := automationExecution{ID: r.ID, At: now.UTC(), Source: r.Source, Action: "restart", Status: "restart-reserved"}
	n.Journal = append([]automationExecution{j}, n.Journal...)
	if len(n.Journal) > automationJournalLimit {
		n.Journal = n.Journal[:automationJournalLimit]
	}
	if !automationValid(n) || a.save(n) != nil {
		a.available = false
		return
	}
	a.state = n
	a.previews = map[string]automationPreview{}
	a.recovery.reserved = rule.ID
	delete(a.recovery.evidence, rule.ID)
	// One attempt per explicit authorization. The disabled state and reservation
	// are durable before any call to Admin. No retry on ambiguous transport.
	a.mu.Unlock()
	status := a.recovery.run(rule.Source, rule.Pin)
	a.mu.Lock()
	switch status {
	case "restart-verified", "restart-rejected", "restart-unverified":
	default:
		status = "restart-unverified"
	}
	n = automationClone(a.state)
	found := false
	for i, v := range n.Journal {
		if v.ID == j.ID && v.At.Equal(j.At) && v.Status == "restart-reserved" {
			n.Journal[i].Status = status
			found = true
			break
		}
	}
	if !found || !automationValid(n) || a.save(n) != nil {
		a.available = false
		return
	}
	a.state = n
	if a.emit != nil {
		sev := platformevents.Warning
		if status == "restart-verified" {
			sev = platformevents.Info
		}
		a.emit(platformevents.Event{Time: time.Now().UTC(), Component: "admin-service", Type: "automation." + status, Message: "automation." + status, Severity: sev, ObjectID: rule.Source})
	}
}

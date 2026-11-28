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
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const managedAlertsConfigPath = "/opt/etc/routerforge/alert-rules.json"
const managedAlertsLimit = 8192

var managedAlerts *platformevents.AlertRules
var managedAlertsCPU *coreCPUUsageState // owned by the existing device observer

func decodeManagedAlertJSON(r io.Reader, v any) error {
	// Read at most limit+1 and reject trailing values; strict schema is validated
	// separately. No request body, secret, path or raw error is reflected.
	b, err := io.ReadAll(io.LimitReader(r, managedAlertsLimit+1))
	if err != nil || len(b) > managedAlertsLimit {
		return errors.New("invalid JSON size")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(v); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func loadManagedAlertConfig(path string) (platformevents.AlertRulesConfig, error) {
	c := platformevents.DefaultAlertRules()
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > managedAlertsLimit {
		return c, errors.New("unsafe rule settings")
	}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) {
		return c, errors.New("settings identity changed")
	}
	c = platformevents.AlertRulesConfig{}
	if err = decodeManagedAlertJSON(f, &c); err != nil {
		return c, err
	}
	return c, c.Validate()
}
func saveManagedAlertConfig(path string, c platformevents.AlertRulesConfig) error {
	if err := c.Validate(); err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if err == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
			return errors.New("unsafe rule settings")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe settings directory")
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return safety.WriteFileAtomic(path, append(b, '\n'), 0600)
}
func registerManagedAlerts(mux *http.ServeMux, auth *authManager) {
	c, err := loadManagedAlertConfig(managedAlertsConfigPath)
	if err == nil {
		managedAlerts, err = platformevents.NewAlertRules(c, emitPlatformEvent)
	}
	registerManagedAlertHandlers(mux, managedAlerts, func(r *http.Request) bool {
		if !auth.authRequired() {
			return true
		}
		u, ok := auth.sessionUser(r)
		return ok && u == "root"
	}, func(c platformevents.AlertRulesConfig) error {
		return saveManagedAlertConfig(managedAlertsConfigPath, c)
	})
}
func registerManagedAlertHandlers(mux *http.ServeMux, a *platformevents.AlertRules, authorize func(*http.Request) bool, save func(platformevents.AlertRulesConfig) error) {
	reject := func(w http.ResponseWriter, status int, code string) {
		writeAuthJSON(w, status, map[string]string{"error": code})
	}
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		if authorize == nil || !authorize(r) {
			reject(w, 403, "ALERT_FORBIDDEN")
			return false
		}
		if !sameOriginRequest(r) {
			reject(w, 403, "ALERT_ORIGIN")
			return false
		}
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			reject(w, 415, "ALERT_JSON_REQUIRED")
			return false
		}
		return true
	}
	mux.HandleFunc("/api/platform/alert-rules", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			reject(w, 405, "ALERT_METHOD")
			return
		}
		if a == nil {
			reject(w, 503, "ALERT_SETTINGS_UNAVAILABLE")
			return
		}
		if r.Method == http.MethodGet {
			writeAuthJSON(w, 200, a.Snapshot(time.Now().UTC()))
			return
		}
		if !allowed(w, r) {
			return
		}
		var c platformevents.AlertRulesConfig
		if decodeManagedAlertJSON(r.Body, &c) != nil || c.Validate() != nil {
			reject(w, 400, "ALERT_INVALID_RULES")
			return
		}
		if err := a.Replace(c, time.Now().UTC(), save); err != nil {
			if err.Error() == "revision conflict" {
				reject(w, 409, "ALERT_REVISION_CONFLICT")
			} else {
				reject(w, 500, "ALERT_SAVE_FAILED")
			}
			return
		}
		writeAuthJSON(w, 200, a.Snapshot(time.Now().UTC()))
	})
	mux.HandleFunc("/api/platform/alert-rules/ack", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowedJSON(w, http.MethodPost)
			return
		}
		if a == nil {
			reject(w, 503, "ALERT_SETTINGS_UNAVAILABLE")
			return
		}
		if !allowed(w, r) {
			return
		}
		var v struct {
			ID string `json:"id"`
		}
		if decodeManagedAlertJSON(r.Body, &v) != nil || len(v.ID) != 36 {
			reject(w, 400, "ALERT_INVALID_ID")
			return
		}
		if !a.Acknowledge(v.ID, time.Now().UTC()) {
			reject(w, 409, "ALERT_EPISODE_NOT_ACTIVE")
			return
		}
		writeAuthJSON(w, 200, a.Snapshot(time.Now().UTC()))
	})
}
func observeManagedResources(now time.Time) {
	a := managedAlerts
	if a == nil {
		return
	}
	if a.Enabled("cpu") {
		if managedAlertsCPU == nil {
			managedAlertsCPU = newCoreCPUUsageState()
			a.Observe("cpu", now, nil)
		} else if v, ok := managedAlertsCPU.sample(); ok {
			a.Observe("cpu", now, []platformevents.AlertSample{{Key: "cpu", Label: "CPU", Value: v}})
		} else {
			a.Observe("cpu", now, nil)
		}
	} else {
		managedAlertsCPU = nil
	}
	if a.Enabled("ram") {
		if v, ok := readCoreRAMUsage(); ok {
			a.Observe("ram", now, []platformevents.AlertSample{{Key: "ram", Label: "RAM", Value: v}})
		} else {
			a.Observe("ram", now, nil)
		}
	}
}
func observeManagedStorage(now time.Time, samples []deviceStorageSample) {
	out := make([]platformevents.AlertSample, 0, len(samples))
	for _, s := range samples {
		out = append(out, platformevents.AlertSample{Key: s.Mount, Label: s.Mount, Value: s.UsedPct, Device: s.Device, FSType: s.FSType, FreeBytes: s.FreeBytes})
	}
	managedAlerts.Observe("storage", now, out)
}
func observeManagedThermal(now time.Time, samples []deviceThermalSample) {
	out := make([]platformevents.AlertSample, 0, len(samples))
	for _, s := range samples {
		out = append(out, platformevents.AlertSample{Key: s.ID, Label: s.Name, Value: s.TempC})
	}
	managedAlerts.Observe("thermal", now, out)
}

// Keep legacy GET contract (source ID, active, context). The new endpoint adds
// episode identity, acknowledged, pending and freshness without breaking clients.
func snapshotManagedLegacyAlerts(now time.Time) []healthAlert {
	out := []healthAlert{}
	if managedAlerts == nil {
		return out
	}
	for _, e := range managedAlerts.Snapshot(now).Episodes {
		if e.ID == "" {
			continue
		}
		age := int64(now.Sub(e.Since).Seconds())
		if age < 0 {
			age = 0
		}
		ctx := map[string]any{"freshness": e.Freshness, "incident_id": e.ID}
		switch e.Kind {
		case "storage":
			ctx["mount"] = e.Label
			ctx["used_pct"] = e.Value
			ctx["device"] = e.Device
			ctx["fs_type"] = e.FSType
			ctx["free_bytes"] = e.FreeBytes
		case "thermal":
			ctx["sensor"] = e.Label
			ctx["temp_c"] = e.Value
		default:
			ctx["used_pct"] = e.Value
		}
		out = append(out, healthAlert{ID: e.Kind + ":" + e.Key, Component: e.Kind, Severity: e.Severity, State: "active", Message: "resource threshold exceeded", Since: e.Since, AgeSeconds: age, Context: ctx})
	}
	return out
}

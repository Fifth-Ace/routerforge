package main

import (
	"bytes"
	"encoding/json"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestWave3UnifiedSourceRules(t *testing.T) {
	now := time.Now().UTC()
	c := defaultLegacyAlertConfig()
	s := newLegacyAlertRules(c, true)
	id, _ := platformevents.NewEventID()
	raw := []healthAlert{{ID: "test", Component: "dns", Context: map[string]any{"source": "dns-upstream", "incident_id": id}}}
	var emitted []platformevents.Event
	mux := http.NewServeMux()
	registerLegacyAlertHandlers(mux, s, func(*http.Request) bool { return true }, func(c legacyAlertConfig) error { return nil }, func(time.Time) []healthAlert { return s.decorate(raw) }, func(e platformevents.Event) { emitted = append(emitted, e) })
	post := func(path string, v any, origin string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(v)
		req := httptest.NewRequest("POST", "http://router"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	c.Notify["dns"] = false
	if r := post("/api/platform/alert-sources", c, "http://other"); r.Code != 403 {
		t.Fatal(r.Code)
	}
	if r := post("/api/platform/alert-sources", c, "http://router"); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	if s.permits("dns") || !s.permits("thermal") {
		t.Fatal("source policy")
	}
	if r := post("/api/platform/alert-sources", c, "http://router"); r.Code != 409 {
		t.Fatal(r.Code)
	}
	for i := 0; i < 2; i++ {
		if r := post("/api/platform/alert-sources/ack", map[string]string{"id": id}, "http://router"); r.Code != 200 {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	if len(emitted) != 1 || emitted[0].IncidentID != id || emitted[0].Recovery {
		t.Fatal(emitted)
	}
	rows := s.decorate(raw)
	if rows[0].Context["acknowledged_at"] == nil || rows[0].Context["notification_muted"] != true {
		t.Fatal(rows)
	}
	s.decorate(nil)
	if len(s.ack) != 0 {
		t.Fatal("stale ack")
	}
	e := platformevents.Event{Time: now, Component: "thermal", Type: "device.thermal.critical", Severity: platformevents.Critical, IncidentID: id}
	if _, ok := deliveryMessage(e); !ok {
		t.Fatal("numeric event not deliverable")
	}
}
func TestWave3LegacyIncidentEscalation(t *testing.T) {
	l := platformevents.NewIncidentLinks()
	now := time.Now().UTC()
	e := l.Link(platformevents.Event{Time: now, Component: "dns", ObjectID: "dns", Type: "module.health.down"})
	if e.IncidentID == "" || l.ActiveID("module", "dns", "dns") != e.IncidentID {
		t.Fatal(e)
	}
	next := l.Link(platformevents.Event{Time: now.Add(time.Minute), Component: "dns", ObjectID: "dns", Type: "module.health.escalated"})
	if next.IncidentID != e.IncidentID {
		t.Fatal(next)
	}
	l.Link(platformevents.Event{Time: now.Add(2 * time.Minute), Component: "dns", ObjectID: "dns", Type: "module.health.recovered"})
	if l.ActiveID("module", "dns", "dns") != "" {
		t.Fatal("not closed")
	}
}

func TestWave3SourceRulesPOSIX(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions")
	}
	path := filepath.Join(t.TempDir(), "source.json")
	c := defaultLegacyAlertConfig()
	c.Notify["network"] = false
	if err := saveLegacyAlertConfig(path, c); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("mode", err)
	}
	got, err := loadLegacyAlertConfig(path)
	if err != nil || got.Notify["network"] || !got.Notify["dns"] {
		t.Fatal(got, err)
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = loadLegacyAlertConfig(path); err == nil {
		t.Fatal("unsafe config accepted")
	}
	if err = saveLegacyAlertConfig(path, c); err == nil {
		t.Fatal("unsafe config replaced")
	}
}

package main

import (
	"bytes"
	"encoding/json"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestManagedAlertsHTTP(t *testing.T) {
	cfg := platformevents.DefaultAlertRules()
	a, _ := platformevents.NewAlertRules(cfg, nil)
	mux := http.NewServeMux()
	writes := 0
	registerManagedAlertHandlers(mux, a, func(r *http.Request) bool { return r.Header.Get("X-Test-Auth") == "yes" }, func(c platformevents.AlertRulesConfig) error { writes++; return nil })
	req := func(method, path, body, origin, auth string) int {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Test-Auth", auth)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	path := "/api/platform/alert-rules"
	b, _ := json.Marshal(cfg)
	body := string(b)
	if req("GET", path, "", "", "yes") != 200 || writes != 0 {
		t.Fatal("GET mutates")
	}
	if req("POST", path, body, "http://other", "yes") != 403 || req("POST", path, body, "", "no") != 403 || req("POST", path, body+" {}", "", "yes") != 400 || req("POST", path, strings.Repeat(" ", 9000)+body, "", "yes") != 400 || writes != 0 {
		t.Fatal("invalid mutation admitted")
	}
	if req("POST", path, body, "http://localhost", "yes") != 200 || writes != 1 || req("POST", path, body, "", "yes") != 409 {
		t.Fatal("revision handling")
	}
	now := time.Now()
	a.Observe("storage", now, []platformevents.AlertSample{{Key: "disk", Label: "disk", Value: 99}})
	id := a.Snapshot(now).Episodes[0].ID
	if req("POST", path+"/ack", `{"id":"`+id+`"}`, "", "yes") != 200 || req("POST", path+"/ack", `{"id":"`+id+`"}`, "", "yes") != 200 {
		t.Fatal("ack")
	}
}
func TestManagedAlertSettingsRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX private file modes require Linux CI")
	}
	path := filepath.Join(t.TempDir(), "rules.json")
	c, e := loadManagedAlertConfig(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = saveManagedAlertConfig(path, c); e != nil {
		t.Fatal(e)
	}
	got, e := loadManagedAlertConfig(path)
	if e != nil || got.Revision != c.Revision {
		t.Fatal(got, e)
	}
	var x platformevents.AlertRulesConfig
	if decodeManagedAlertJSON(bytes.NewBufferString(`{"unknown":1}`), &x) == nil {
		t.Fatal("unknown field accepted")
	}
}

package lite

import (
	"encoding/json"
	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWave3AppliedHealth(t *testing.T) {
	// No Store: a draft read would panic. No real engine, socket or DNS probes.
	m := &Manager{engine: &Engine{}, revision: "test-applied", applied: dr.Config{Upstreams: []dr.Upstream{{ID: "applied"}}}, Health: NewUpstreamHealthTracker()}
	req := httptest.NewRequest(http.MethodGet, "/v1/service/upstreams/applied-health", nil)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, req)
	var v struct {
		Active    bool                 `json:"active"`
		Revision  string               `json:"revision"`
		Upstreams []UpstreamHealthView `json:"upstreams"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || !v.Active || v.Revision != "test-applied" || len(v.Upstreams) != 1 || v.Upstreams[0].ID != "applied" || v.Upstreams[0].Status != "UNKNOWN" {
		t.Fatal(w.Code, w.Body.String())
	}
	m.maintenance = true
	w = httptest.NewRecorder()
	m.ServeHTTP(w, req)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Active || len(v.Upstreams) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/service/upstreams/applied-health", nil))
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
}

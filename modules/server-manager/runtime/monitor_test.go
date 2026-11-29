package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

func monitorState(t *testing.T, enabled bool) contract.State {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(testCatalogue(t), &doc); err != nil {
		t.Fatal(err)
	}
	c := doc["connections"].([]any)[0].(map[string]any)
	c["purpose"] = "monitor"
	c["enabled"] = true
	d := doc["devices"].([]any)[0].(map[string]any)
	d["enabled"] = true
	p := doc["checkPolicies"].([]any)[0].(map[string]any)
	p["enabled"] = enabled
	b, e := json.Marshal(doc)
	if e != nil {
		t.Fatal(e)
	}
	if e = contract.ValidateCatalog(b); e != nil {
		t.Fatal(e)
	}
	return contract.State{Current: contract.Revision{ETag: "rev1", Generation: 1, Catalog: b}}
}
func TestMonitorOptInAndHistory(t *testing.T) {
	st := monitorState(t, false)
	m := newMonitor()
	count := 0
	run := func(context.Context, target) sample { count++; return sample{Status: "up", At: time.Now().UTC()} }
	m.tick(context.Background(), fixed{state: st}, time.Now(), run)
	if count != 0 {
		t.Fatal("disabled policy ran")
	}
	st = monitorState(t, true)
	for i := 0; i < 12; i++ {
		m.tick(context.Background(), fixed{state: st}, time.Now().Add(time.Hour), run)
	}
	rows := m.snapshot("rev1")["checks"].([]checkRow)
	if count != 12 || len(rows) != 1 || len(rows[0].History) != maxHistory {
		t.Fatal(count, rows)
	}
	if len(m.snapshot("rev2")["checks"].([]checkRow)) != 0 {
		t.Fatal("stale history")
	}
	st.Current.ETag = "rev2"
	m.tick(context.Background(), fixed{state: st}, time.Now(), run)
	if len(m.snapshot("rev2")["checks"].([]checkRow)[0].History) != 1 {
		t.Fatal("old history retained")
	}
	h := handler(fixed{state: st}, m)
	if w := request(h, "GET", "/v1/checks"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(h, "POST", "/v1/checks"); w.Code != 405 {
		t.Fatal(w.Code)
	}
}
func TestBlockedMonitorAddresses(t *testing.T) {
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "::1", "::ffff:127.0.0.1", "169.254.169.254", "fe80::1", "224.0.0.1", "100.100.100.200", "fd00:ec2::254", "168.63.129.16"} {
		if allowedAddress(netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	for _, ip := range []string{"192.168.10.1", "10.0.0.1", "8.8.8.8", "2001:4860:4860::8888"} {
		if !allowedAddress(netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
}

func TestMonitorNativeHTTPAndTCP(t *testing.T) {
	var redirects atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "HEAD" {
			t.Error("non HEAD request")
		}
		if r.URL.Path == "/other" {
			redirects.Add(1)
			w.WriteHeader(200)
			return
		}
		http.Redirect(w, r, "/other", 302)
	}))
	defer srv.Close()
	targetFor := func(raw, scheme string) target {
		u, e := url.Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		p, e := strconv.Atoi(u.Port())
		if e != nil {
			t.Fatal(e)
		}
		return target{C: checkConnection{Protocol: scheme, TimeoutMs: 2000}, P: checkPolicy{TimeoutMs: 2000}, E: endpoint{Host: "fixture.invalid", Port: p, Scheme: scheme}}
	}
	resolver := func(context.Context, string) (netip.Addr, error) { return netip.MustParseAddr("127.0.0.1"), nil }
	a := targetFor(srv.URL, "http")
	got := probeWithResolver(context.Background(), a, resolver)
	if got.Status != "up" || got.HTTPStatus != 302 || redirects.Load() != 0 {
		t.Fatal(got)
	}
	a.C.Protocol = "tcp"
	got = probeWithResolver(context.Background(), a, resolver)
	if got.Status != "up" {
		t.Fatal(got)
	}
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("invalid certificate accepted") }))
	defer secure.Close()
	got = probeWithResolver(context.Background(), targetFor(secure.URL, "https"), resolver)
	if got.Status != "down" || got.Error != "HTTP_OR_TLS_FAILED" {
		t.Fatal(got)
	}
}

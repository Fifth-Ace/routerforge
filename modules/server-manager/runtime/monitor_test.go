package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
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
	for i := 0; i < maxHistory+4; i++ {
		m.tick(context.Background(), fixed{state: st}, time.Now().Add(time.Hour), run)
	}
	rows := m.snapshot("rev1")["checks"].([]checkRow)
	if count != maxHistory+4 || len(rows) != 1 || len(rows[0].History) != maxHistory {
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

func TestMonitorRFSHistoryRetainsChartSamples(t *testing.T) {
	st := monitorState(t, true)
	m := newMonitor()
	payload := func(cpu int) json.RawMessage {
		return json.RawMessage(`{"cpuPercent":` + strconv.Itoa(cpu) + `,"memory":{"usedBytes":25,"totalBytes":100},"filesystems":[{"mount":"/","usedBytes":55,"totalBytes":100}],"network":[{"interface":"eth0","rxBps":1024,"txBps":null,"rxBytes":123}],"system":{"os":"fixture"},"uptimeSec":123}`)
	}
	step := func(row sample) {
		m.tick(context.Background(), fixed{state: st}, time.Now().Add(time.Hour), func(context.Context, target) sample { return row })
	}
	step(sample{Status: "up", Metrics: payload(10)})
	step(sample{Status: "down"})
	rows := m.snapshot("rev1")["checks"].([]checkRow)
	if !strings.Contains(string(rows[0].History[0].Metrics), `"system"`) || rows[0].History[1].Metrics != nil {
		t.Fatal("failure erased last success or invented metrics", rows)
	}
	step(sample{Status: "up", Metrics: payload(30)})
	rows = m.snapshot("rev1")["checks"].([]checkRow)
	old := string(rows[0].History[0].Metrics)
	for _, want := range []string{`"cpuPercent":10`, `"usedBytes":25`, `"mount":"/"`, `"rxBps":1024`, `"txBps":null`} {
		if !strings.Contains(old, want) {
			t.Fatal("missing old chart value", want, old)
		}
	}
	if strings.Contains(old, `"system"`) || strings.Contains(old, `"rxBytes"`) || !strings.Contains(string(rows[0].History[2].Metrics), `"system"`) {
		t.Fatal("historical/full snapshot contract", rows)
	}
	for i := 0; i < maxHistory+4; i++ {
		step(sample{Status: "up", Metrics: payload(i)})
	}
	rows = m.snapshot("rev1")["checks"].([]checkRow)
	if len(rows[0].History) != maxHistory {
		t.Fatal("history bound")
	}
	for i, row := range rows[0].History {
		if len(row.Metrics) == 0 || (i < maxHistory-1 && len(row.Metrics) > maxChartMetricsBytes) {
			t.Fatal("missing or oversized history", i)
		}
	}
	m.clear()
	if len(m.snapshot("rev1")["checks"].([]checkRow)) != 0 {
		t.Fatal("clear retained metrics")
	}
}

func TestCompactChartMetricsBound(t *testing.T) {
	var rows []map[string]any
	for i := 0; i < 256; i++ {
		rows = append(rows, map[string]any{"interface": strings.Repeat("x", 40) + strconv.Itoa(i), "rxBps": 123, "txBps": 456})
	}
	raw, _ := json.Marshal(map[string]any{"cpuPercent": 12, "network": rows})
	got := compactChartMetrics(raw)
	if len(got) > maxChartMetricsBytes || !strings.Contains(string(got), `"cpuPercent":12`) || strings.Contains(string(got), `"network"`) {
		t.Fatal("oversized chart contract", len(got), string(got))
	}
	if compactChartMetrics(json.RawMessage(`null`)) != nil {
		t.Fatal("invalid history accepted")
	}
	if maxChecks*(maxCurrentMetricsBytes+(maxHistory-1)*maxChartMetricsBytes) >= 3<<20 {
		t.Fatal("insufficient proxy response headroom")
	}
}

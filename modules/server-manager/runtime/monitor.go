package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const monitoringMarker = "/opt/etc/routerforge/server-manager.monitoring-enabled"
const maxChecks = 32
const maxHistory = 60

// A full current sample plus 59 bounded chart samples per connection stays
// below Core's existing 4 MiB response limit even at maxChecks (32).
const maxCurrentMetricsBytes = 32 << 10
const maxChartMetricsBytes = 1 << 10

type endpoint struct {
	ID              string
	Scheme          string
	Host            string
	Port            int
	Priority        int
	TrustProfileRef *string
	PublicPath      string
}
type checkConnection struct {
	ID            string
	DeviceID      string
	Protocol      string
	AdapterID     string
	Purpose       string
	Enabled       bool
	TimeoutMs     int
	Endpoints     []endpoint
	CredentialRef *string
}
type checkPolicy struct {
	ConnectionID string
	Enabled      bool
	IntervalSec  int
	TimeoutMs    int
	MaxRetries   int
	BackoffSec   int
}
type target struct {
	C checkConnection
	P checkPolicy
	E endpoint
}
type sample struct {
	At         time.Time       `json:"at"`
	Status     string          `json:"status"`
	LatencyMs  int64           `json:"latencyMs"`
	HTTPStatus int             `json:"httpStatus,omitempty"`
	Error      string          `json:"error,omitempty"`
	Metrics    json.RawMessage `json:"metrics,omitempty"`
	ObservedAt string          `json:"observedAt,omitempty"`
	Partial    bool            `json:"partial,omitempty"`
}
type checkRow struct {
	ConnectionID string   `json:"connectionId"`
	History      []sample `json:"history"`
	FreshUntil   string   `json:"freshUntil,omitempty"`
	next         time.Time
	attempts     int
}
type monitor struct {
	mu          sync.Mutex
	etag        string
	rows        map[string]checkRow
	limited     bool
	cursor      int
	epoch       uint64
	credentials credentialStore
	credMu      sync.Mutex
	doctor      *doctorState
}

func newMonitor() *monitor {
	return &monitor{rows: map[string]checkRow{}, credentials: credentialStore{dir: rfsCredentialDir}}
}

// Only explicitly enabled monitor policies on enabled devices are active.
// The API cannot supply arbitrary hosts; the validated Core catalogue is authoritative.
func targets(s contract.State) ([]target, bool, error) {
	if err := contract.ValidateCatalog(s.Current.Catalog); err != nil {
		return nil, false, err
	}
	var doc struct {
		Devices       []device
		Connections   []checkConnection
		CheckPolicies []checkPolicy
	}
	if err := json.Unmarshal(s.Current.Catalog, &doc); err != nil {
		return nil, false, err
	}
	enabled := map[string]bool{}
	for _, d := range doc.Devices {
		enabled[d.ID] = d.Enabled
	}
	policies := map[string]checkPolicy{}
	for _, p := range doc.CheckPolicies {
		if p.Enabled {
			policies[p.ConnectionID] = p
		}
	}
	out := []target{}
	for _, c := range doc.Connections {
		p, ok := policies[c.ID]
		if !ok || !c.Enabled || !enabled[c.DeviceID] || c.Purpose != "monitor" {
			continue
		}
		switch c.Protocol {
		case "http", "https", "tcp", "icmp":
		default:
			continue
		}
		if c.AdapterID == "rfs-api" && !rfsConnection(c) {
			continue
		}
		if len(c.Endpoints) == 0 {
			continue
		}
		sort.Slice(c.Endpoints, func(i, j int) bool {
			if c.Endpoints[i].Priority == c.Endpoints[j].Priority {
				return c.Endpoints[i].ID < c.Endpoints[j].ID
			}
			return c.Endpoints[i].Priority < c.Endpoints[j].Priority
		})
		out = append(out, target{c, p, c.Endpoints[0]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].C.ID < out[j].C.ID })
	limited := len(out) > maxChecks
	if limited {
		out = out[:maxChecks]
	}
	return out, limited, nil
}
func allowedAddress(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !a.IsLinkLocalMulticast() && !a.IsMulticast() && !netip.MustParsePrefix("100.100.100.200/32").Contains(a) && !netip.MustParsePrefix("fd00:ec2::254/128").Contains(a) && !netip.MustParsePrefix("168.63.129.16/32").Contains(a) && !netip.MustParsePrefix("192.0.0.0/24").Contains(a)
}
func resolve(ctx context.Context, host string) (netip.Addr, error) {
	if a, e := netip.ParseAddr(host); e == nil {
		if allowedAddress(a) {
			return a.Unmap(), nil
		}
		return netip.Addr{}, fmt.Errorf("address blocked")
	}
	addrs, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return netip.Addr{}, e
	}
	if len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("no addresses")
	}
	for _, a := range addrs {
		if !allowedAddress(a) {
			return netip.Addr{}, fmt.Errorf("address blocked")
		}
	}
	return addrs[0].Unmap(), nil
}
func probe(ctx context.Context, t target) sample { return probeWithResolver(ctx, t, resolve) }
func probeWithResolver(ctx context.Context, t target, resolver func(context.Context, string) (netip.Addr, error)) sample {
	return probeAtPath(ctx, t, resolver, "/")
}
func probeAtPath(ctx context.Context, t target, resolver func(context.Context, string) (netip.Addr, error), path string) (out sample) {
	start := time.Now()
	out = sample{At: start.UTC(), Status: "down"}
	defer func() { out.LatencyMs = time.Since(start).Milliseconds() }()
	limit := t.P.TimeoutMs
	if t.C.TimeoutMs < limit {
		limit = t.C.TimeoutMs
	}
	if limit > 5000 {
		limit = 5000
	}
	if limit < 100 {
		limit = 100
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(limit)*time.Millisecond)
	defer cancel()
	ip, e := resolver(ctx, t.E.Host)
	if e != nil {
		out.Error = "RESOLVE_OR_ADDRESS_BLOCKED"
		return out
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(t.E.Port))
	switch t.C.Protocol {
	case "icmp":
		name := "ping"
		if ip.Is6() {
			name = "ping6"
		}
		path, e := exec.LookPath(name)
		if e != nil {
			out.Status = "unsupported"
			out.Error = "PING_UNAVAILABLE"
			return out
		}
		cmd, e := safety.CommandContext(ctx, path, "-c", "1", "-W", "2", ip.String())
		if e == nil {
			e = cmd.Run()
		}
		if e != nil {
			out.Error = "ICMP_FAILED"
		} else {
			out.Status = "up"
		}
	case "tcp":
		c, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if e != nil {
			out.Error = "TCP_FAILED"
		} else {
			c.Close()
			out.Status = "up"
		}
	case "http", "https":
		tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(c, "tcp", addr)
		}}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, e := http.NewRequestWithContext(ctx, http.MethodHead, t.C.Protocol+"://"+net.JoinHostPort(t.E.Host, strconv.Itoa(t.E.Port))+path, nil)
		if e != nil {
			out.Error = "HTTP_REQUEST_FAILED"
			return out
		}
		resp, e := client.Do(req)
		if e != nil {
			out.Error = "HTTP_OR_TLS_FAILED"
		} else {
			resp.Body.Close()
			out.HTTPStatus = resp.StatusCode
			out.Status = "up"
			if resp.StatusCode >= 400 {
				out.Status = "http-error"
			}
		}
	}
	return out
}

// Only retain fields used by historical resource charts. Never synthesize
// a missing number. Older system metadata and cumulative counters are not needed.
func compactChartMetrics(raw json.RawMessage) json.RawMessage {
	var input map[string]json.RawMessage
	if json.Unmarshal(raw, &input) != nil || input == nil {
		return nil
	}
	out := map[string]json.RawMessage{}
	for _, key := range []string{"cpuPercent", "memory", "swap"} {
		if v, ok := input[key]; ok {
			out[key] = v
		}
	}
	var disks []map[string]json.RawMessage
	if json.Unmarshal(input["filesystems"], &disks) == nil {
		for _, d := range disks {
			if string(d["mount"]) == `"/"` {
				v, _ := json.Marshal([]map[string]json.RawMessage{{"mount": d["mount"], "usedBytes": d["usedBytes"], "totalBytes": d["totalBytes"]}})
				out["filesystems"] = v
				break
			}
		}
	}
	var network []map[string]json.RawMessage
	if json.Unmarshal(input["network"], &network) == nil {
		rows := make([]map[string]json.RawMessage, 0, len(network))
		for _, n := range network {
			row := map[string]json.RawMessage{}
			for _, key := range []string{"interface", "rxBps", "txBps"} {
				if v, ok := n[key]; ok {
					row[key] = v
				}
			}
			rows = append(rows, row)
		}
		v, _ := json.Marshal(rows)
		out["network"] = v
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	if len(b) > maxChartMetricsBytes {
		// Extremely large interface lists cannot crowd out CPU/RAM history.
		delete(out, "network")
		b, err = json.Marshal(out)
	}
	if err != nil || len(b) > maxChartMetricsBytes || len(out) == 0 {
		return nil
	}
	return b
}

func (m *monitor) tick(ctx context.Context, store catalogueReader, now time.Time, run func(context.Context, target) sample) {
	s, e := store.Get()
	if e != nil {
		m.mu.Lock()
		m.etag = ""
		m.rows = map[string]checkRow{}
		m.limited = false
		m.mu.Unlock()
		return
	}
	ts, limited, e := targets(s)
	if e != nil {
		return
	}
	m.mu.Lock()
	if m.etag != s.Current.ETag {
		m.rows = map[string]checkRow{}
		m.etag = s.Current.ETag
		m.cursor = 0
	}
	m.limited = limited
	var chosen *target
	for i := 0; i < len(ts); i++ {
		j := (m.cursor + i) % len(ts)
		t := ts[j]
		if !now.Before(m.rows[t.C.ID].next) {
			chosen = &t
			m.cursor = (j + 1) % len(ts)
			break
		}
	}
	epoch := m.epoch
	m.mu.Unlock()
	if chosen == nil {
		return
	}
	result := run(ctx, *chosen)
	if ctx.Err() != nil {
		return
	}
	latest, e := store.Get()
	if e != nil || latest.Current.ETag != s.Current.ETag {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.epoch != epoch {
		return
	}
	r := m.rows[chosen.C.ID]
	r.ConnectionID = chosen.C.ID
	// A failed poll must not erase the last successful full snapshot. Only
	// demote that snapshot when a new successful metrics sample replaces it.
	if result.Status == "up" && len(result.Metrics) != 0 {
		if len(result.Metrics) > maxCurrentMetricsBytes {
			result.Metrics = compactChartMetrics(result.Metrics)
			result.Partial = true
		}
		if len(result.Metrics) != 0 {
			for i := len(r.History) - 1; i >= 0; i-- {
				if len(r.History[i].Metrics) != 0 {
					r.History[i].Metrics = compactChartMetrics(r.History[i].Metrics)
					break
				}
			}
		}
	}
	r.History = append(r.History, result)
	if len(r.History) > maxHistory {
		copy(r.History, r.History[len(r.History)-maxHistory:])
		clear(r.History[maxHistory:])
		r.History = r.History[:maxHistory]
	}
	delay := chosen.P.IntervalSec
	if result.Status != "up" && result.Status != "unsupported" && r.attempts < chosen.P.MaxRetries {
		r.attempts++
		delay = chosen.P.BackoffSec
		if delay < 30 {
			delay = 30
		}
	} else {
		r.attempts = 0
	}
	r.next = time.Now().Add(time.Duration(delay) * time.Second)
	m.rows[chosen.C.ID] = r
}
func pollingEnabled() bool {
	st, e := os.Lstat(monitoringMarker)
	return e == nil && st.Mode().IsRegular()
}
func (m *monitor) clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.epoch++
	m.etag = ""
	m.rows = map[string]checkRow{}
	m.limited = false
	m.cursor = 0
}
func (m *monitor) loop(ctx context.Context, s catalogueReader) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if m.doctor != nil {
				m.doctor.tick(ctx, m, s, now)
			}
			if pollingEnabled() {
				m.tick(ctx, s, now, m.probe)
			} else {
				m.clear()
			}
		}
	}
}
func (m *monitor) snapshot(etag string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := []checkRow{}
	limited := false
	if etag == m.etag {
		limited = m.limited
		for _, r := range m.rows {
			r.History = append([]sample{}, r.History...)
			if !r.next.IsZero() {
				r.FreshUntil = r.next.Add(time.Duration(maxChecks*10+15) * time.Second).UTC().Format(time.RFC3339Nano)
			}
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ConnectionID < rows[j].ConnectionID })
	return map[string]any{"schemaVersion": 1, "checks": rows, "limited": limited, "historyLimit": maxHistory, "maxChecks": maxChecks}
}

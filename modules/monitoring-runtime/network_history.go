package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const f12InterfaceLimit = 32
const f12HistoryLimit = 288
const f12Bucket = 5 * time.Minute

type f12NetPoint struct {
	At      time.Time `json:"at"`
	RXBPS   float64   `json:"rx_bps"`
	TXBPS   float64   `json:"tx_bps"`
	Errors  uint64    `json:"errors_delta"`
	Drops   uint64    `json:"drops_delta"`
	Seconds float64   `json:"observed_seconds"`
}
type f12NetState struct {
	identity string
	last     netCounters
	at       time.Time
	Points   []f12NetPoint
}
type f12ConntrackPoint struct {
	At    time.Time `json:"at"`
	Count int       `json:"count"`
	Max   int       `json:"max"`
}
type f12RouteChange struct {
	At     time.Time `json:"at"`
	Routes []string  `json:"routes"`
}
type f12NetworkHistory struct {
	mu         sync.Mutex
	states     map[string]f12NetState
	conntrack  []f12ConntrackPoint
	routes     []f12RouteChange
	routeKey   string
	routeKnown bool
	sampled    time.Time
}

func f12CountersValid(a, b netCounters) bool {
	return b.RXBytes >= a.RXBytes && b.TXBytes >= a.TXBytes && b.RXPackets >= a.RXPackets && b.TXPackets >= a.TXPackets && b.RXErrors >= a.RXErrors && b.TXErrors >= a.TXErrors && b.RXDrops >= a.RXDrops && b.TXDrops >= a.TXDrops
}
func f12ReadConntrack() (int, int, bool) {
	read := func(p string) (int, bool) {
		b, e := os.ReadFile(p)
		if e != nil {
			return 0, false
		}
		v, e := strconv.Atoi(strings.TrimSpace(string(b)))
		return v, e == nil && v >= 0
	}
	a, ok := read("/proc/sys/net/netfilter/nf_conntrack_count")
	b, ok2 := read("/proc/sys/net/netfilter/nf_conntrack_max")
	return a, b, ok && ok2 && b > 0
}
func f12InterfaceIdentity() map[string]string {
	out := map[string]string{}
	ifaces, e := net.Interfaces()
	if e != nil {
		return out
	}
	for _, i := range ifaces {
		out[i.Name] = strconv.Itoa(i.Index) + "|" + i.HardwareAddr.String()
	}
	return out
}
func f12InterfaceKind(name string) string {
	if name == "lo" {
		return "loopback"
	}
	base := filepath.Join("/sys/class/net", name)
	if _, err := os.Stat(filepath.Join(base, "bridge")); err == nil {
		return "bridge"
	}
	if _, err := os.Stat(filepath.Join("/proc/net/vlan", name)); err == nil {
		return "vlan"
	}
	if _, err := os.Stat(filepath.Join(base, "wireless")); err == nil {
		return "wireless"
	}
	if _, err := os.Stat(filepath.Join(base, "device")); err == nil {
		return "hardware-backed"
	}
	if p, err := os.Readlink(base); err == nil && strings.Contains(p, "/virtual/") {
		return "virtual"
	}
	return "unknown"
}
func f12DefaultRoutes() ([]string, bool) {
	b, e := os.ReadFile("/proc/net/route")
	if e != nil {
		return nil, false
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) == 0 || !strings.Contains(lines[0], "Destination") {
		return nil, false
	}
	rows := []string{}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) < 11 {
			return nil, false
		}
		if f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil {
			return nil, false
		}
		if flags&1 == 0 {
			continue
		}
		gateway, ok := decodeIPv4RouteHex(f[2])
		if !ok {
			return nil, false
		}
		rows = append(rows, f[0]+" via "+gateway+" metric "+f[6])
		if len(rows) > 32 {
			return nil, false
		}
	}
	sort.Strings(rows)
	return rows, true
}

// One passive observation from the existing collector. No probing or packet capture.
func (h *f12NetworkHistory) observe(now time.Time, current map[string]netCounters, ids map[string]string, ctCount, ctMax int, ctOK bool, routes []string, routesOK bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.sampled.IsZero() && now.Sub(h.sampled) < time.Second {
		return
	}
	h.sampled = now
	next := map[string]f12NetState{}
	names := make([]string, 0, len(current))
	for name := range current {
		if name != "lo" && ids[name] != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if len(next) >= f12InterfaceLimit {
			break
		}
		cur := current[name]
		old, ok := h.states[name]
		s := f12NetState{identity: ids[name], last: cur, at: now, Points: []f12NetPoint{}}
		elapsed := now.Sub(old.at).Seconds()
		if ok && old.identity == s.identity && elapsed > 0 && f12CountersValid(old.last, cur) {
			for _, p := range old.Points {
				if !p.At.Before(now.Add(-24*time.Hour)) && !p.At.After(now) {
					s.Points = append(s.Points, p)
				}
			}
			// Do not fill missing intervals or smear counters across an unobserved gap.
			if elapsed <= 60 {
				p := f12NetPoint{At: now.Truncate(f12Bucket), RXBPS: float64(cur.RXBytes-old.last.RXBytes) / elapsed, TXBPS: float64(cur.TXBytes-old.last.TXBytes) / elapsed, Errors: (cur.RXErrors - old.last.RXErrors) + (cur.TXErrors - old.last.TXErrors), Drops: (cur.RXDrops - old.last.RXDrops) + (cur.TXDrops - old.last.TXDrops), Seconds: elapsed}
				if n := len(s.Points); n > 0 && s.Points[n-1].At.Equal(p.At) {
					q := &s.Points[n-1]
					d := q.Seconds + p.Seconds
					q.RXBPS = (q.RXBPS*q.Seconds + p.RXBPS*p.Seconds) / d
					q.TXBPS = (q.TXBPS*q.Seconds + p.TXBPS*p.Seconds) / d
					q.Errors += p.Errors
					q.Drops += p.Drops
					q.Seconds = d
				} else {
					s.Points = append(s.Points, p)
				}
			}
		}
		if len(s.Points) > f12HistoryLimit {
			s.Points = s.Points[len(s.Points)-f12HistoryLimit:]
		}
		next[name] = s
	}
	h.states = next
	if ctOK && ctCount >= 0 && ctMax > 0 {
		p := f12ConntrackPoint{now.Truncate(f12Bucket), ctCount, ctMax}
		if n := len(h.conntrack); n > 0 && h.conntrack[n-1].At.Equal(p.At) {
			h.conntrack[n-1] = p
		} else {
			h.conntrack = append(h.conntrack, p)
		}
	}
	keptCT := []f12ConntrackPoint{}
	for _, p := range h.conntrack {
		if !p.At.Before(now.Add(-24*time.Hour)) && !p.At.After(now) {
			keptCT = append(keptCT, p)
		}
	}
	if len(keptCT) > f12HistoryLimit {
		keptCT = keptCT[len(keptCT)-f12HistoryLimit:]
	}
	h.conntrack = keptCT
	if routesOK {
		key := strings.Join(routes, "\n")
		if !h.routeKnown || key != h.routeKey {
			h.routes = append(h.routes, f12RouteChange{now, append([]string{}, routes...)})
			h.routeKey = key
			h.routeKnown = true
		}
	}
	keptRoutes := []f12RouteChange{}
	for _, p := range h.routes {
		if !p.At.Before(now.Add(-24*time.Hour)) && !p.At.After(now) {
			keptRoutes = append(keptRoutes, p)
		}
	}
	if len(keptRoutes) > 64 {
		keptRoutes = keptRoutes[len(keptRoutes)-64:]
	}
	h.routes = keptRoutes
}
func (h *f12NetworkHistory) view(name string, now time.Time) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	names := []string{}
	for n := range h.states {
		names = append(names, n)
	}
	sort.Strings(names)
	points := append([]f12NetPoint{}, h.states[name].Points...)
	return map[string]any{"scope": "local-process-memory", "sampled_at": h.sampled, "fresh": h.states[name].identity != "" && !h.sampled.IsZero() && now.Sub(h.sampled) >= 0 && now.Sub(h.sampled) <= 60*time.Second, "bucket_seconds": 300, "interfaces": names, "selected": name, "points": points, "conntrack": append([]f12ConntrackPoint{}, h.conntrack...), "default_route_changes": append([]f12RouteChange{}, h.routes...), "mutation_api": false}
}
func (n *networkCollector) collectF12(now time.Time, current map[string]netCounters) {
	if !n.lastF12.IsZero() && now.Sub(n.lastF12) < 14*time.Second {
		return
	}
	n.lastF12 = now
	count, max, ok := f12ReadConntrack()
	routes, routeOK := f12DefaultRoutes()
	n.historyF12.observe(now, current, f12InterfaceIdentity(), count, max, ok, routes, routeOK)
}
func (n *networkCollector) historyHandlerF12(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("interface")
	if len(q) > 1 || len(name) > 64 || len(q["interface"]) > 1 || (len(q) == 1 && !q.Has("interface")) {
		writeJSON(w, 400, map[string]string{"error": "invalid interface query"})
		return
	}
	writeJSON(w, 200, n.historyF12.view(name, time.Now()))
}

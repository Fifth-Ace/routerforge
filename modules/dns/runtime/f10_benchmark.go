package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"time"
)

const f10BenchDomain = "example.org"

var f10BenchmarkSlot = make(chan struct{}, 1)

type f10BenchRequest struct {
	Kind     string `json:"kind"`
	Port     uint16 `json:"port"`
	Address  string `json:"address,omitempty"`
	Profile  string `json:"profile,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Target   string `json:"target,omitempty"`
	SNI      string `json:"sni,omitempty"`
}
type f10BenchSample struct {
	QType   string   `json:"qtype"`
	Status  string   `json:"status"`
	RCode   string   `json:"rcode,omitempty"`
	Answers uint16   `json:"answers"`
	RTTMS   *float64 `json:"rtt_ms,omitempty"`
}

// f10BenchRouteObservation describes discovery metadata, not packet routing proof.
// A false IPv4 default flag means discovery did not report one.
type f10BenchRouteObservation struct {
	PolicyMark           uint32     `json:"policy_mark"`
	PolicyTable          int        `json:"policy_table"`
	LinuxInterface       string     `json:"linux_interface,omitempty"`
	IPv4DefaultObserved  bool       `json:"ipv4_default_observed"`
	DiscoveryAt          time.Time  `json:"discovery_at"`
	DiagnosticStatus     string     `json:"diagnostic_status,omitempty"`
	DiagnosticStage      string     `json:"diagnostic_stage,omitempty"`
	DiagnosticAssessment string     `json:"diagnostic_assessment,omitempty"`
	DiagnosticAt         *time.Time `json:"diagnostic_at,omitempty"`
}
type f10BenchResult struct {
	RouteObservation *f10BenchRouteObservation `json:"route_observation,omitempty"`
	Path             string                    `json:"path"`
	Endpoint         string                    `json:"endpoint"`
	Profile          string                    `json:"profile,omitempty"`
	Started          time.Time                 `json:"started_at"`
	Domain           string                    `json:"domain"`
	Samples          []f10BenchSample          `json:"samples"`
	ValidReplies     int                       `json:"valid_replies"`
	Min              *float64                  `json:"min_ms,omitempty"`
	Avg              *float64                  `json:"avg_ms,omitempty"`
	P95              *float64                  `json:"p95_ms,omitempty"`
	Max              *float64                  `json:"max_ms,omitempty"`
	ChangesApplied   bool                      `json:"changes_applied"`
}

// Only the currently discovered exact native resolver identity is eligible.
// This is the same local proxy address used by the existing health check.
func (s *Store) f10NativeEndpoint(req f10BenchRequest, now time.Time) (string, bool) {
	endpoint, _, ok := s.f10NativeEndpointEvidence(req, now)
	return endpoint, ok
}
func (s *Store) f10NativeEndpointEvidence(req f10BenchRequest, now time.Time) (string, *f10BenchRouteObservation, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastDiscovery.IsZero() || now.Sub(s.lastDiscovery) > 5*time.Minute || s.lastDiscovery.After(now.Add(time.Second)) || s.discoveryError != "" {
		return "", nil, false
	}
	st := s.upstreams[req.Port]
	if st == nil || req.Port < 1025 || req.Address != "" {
		return "", nil, false
	}
	m := st.meta
	if m.Profile == "Unknown" || m.Target == "unknown" || (m.Protocol != "DoT" && m.Protocol != "DoH") || m.Profile != req.Profile || m.Target != req.Target || m.Protocol != req.Protocol || m.SNI != req.SNI {
		return "", nil, false
	}
	evidence := &f10BenchRouteObservation{PolicyMark: m.PolicyMark, PolicyTable: m.PolicyTable, LinuxInterface: m.LinuxInterface, IPv4DefaultObserved: m.PolicyHasDefault, DiscoveryAt: s.lastDiscovery.UTC()}
	if d := st.diagnostic; d.LastRun != nil {
		at := d.LastRun.UTC()
		evidence.DiagnosticAt = &at
		evidence.DiagnosticStatus = d.Status
		evidence.DiagnosticStage = d.Stage
		evidence.DiagnosticAssessment = d.Assessment
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(int(m.Port))), evidence, true
}
func f10PlainEndpoint(req f10BenchRequest) (string, bool) {
	// The tracker holds discovered name servers, not arbitrary request targets.
	ip := net.ParseIP(req.Address)
	if req.Port != 53 || req.Profile != "" || req.Protocol != "" || req.Target != "" || req.SNI != "" || ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || !plainDNS.IsResolver(ip.String(), req.Port) {
		return "", false
	}
	return net.JoinHostPort(ip.String(), "53"), true
}
func f10BenchSampleUDP(ctx context.Context, endpoint string, qtype uint16) f10BenchSample {
	name := "A"
	if qtype == 28 {
		name = "AAAA"
	}
	out := f10BenchSample{QType: name, Status: "NETWORK_ERROR"}
	ctx, cancel := context.WithTimeout(ctx, 1100*time.Millisecond)
	defer cancel()
	var random [2]byte
	if _, err := rand.Read(random[:]); err != nil {
		out.Status = "RANDOM_UNAVAILABLE"
		return out
	}
	id := binary.BigEndian.Uint16(random[:])
	q := buildDNSQuery(id, f10BenchDomain, qtype)
	start := time.Now()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", endpoint)
	if err != nil {
		if ctx.Err() != nil {
			out.Status = "TIMEOUT_OR_CANCELLED"
		}
		return out
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if _, err = conn.Write(q); err != nil {
		return out
	}
	buf := make([]byte, 65536)
	n, err := conn.Read(buf)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			out.Status = "TIMEOUT"
		}
		return out
	}
	msg := buf[:n]
	d, ok := parseDNSMessage(msg)
	if !ok || !d.QR || d.ID != id || d.QDCount != 1 || d.QName != f10BenchDomain || d.QType != qtype || binary.BigEndian.Uint16(msg[2:4])&0x7800 != 0 {
		out.Status = "INVALID_RESPONSE"
		return out
	}
	_, off, ok := parseDNSName(msg, 12)
	if !ok || off+4 > len(msg) || binary.BigEndian.Uint16(msg[off+2:off+4]) != 1 {
		out.Status = "INVALID_RESPONSE"
		return out
	}
	if binary.BigEndian.Uint16(msg[2:4])&0x0200 != 0 {
		out.Status = "TRUNCATED"
		return out
	}
	// Verify the bounded RR envelope, not just the header answer count.
	pos := off + 4
	for _, countAt := range []int{6, 8, 10} {
		count := int(binary.BigEndian.Uint16(msg[countAt : countAt+2]))
		if count > 4096 {
			out.Status = "INVALID_RESPONSE"
			return out
		}
		for i := 0; i < count; i++ {
			_, next, ok := parseDNSName(msg, pos)
			if !ok || next+10 > len(msg) {
				out.Status = "INVALID_RESPONSE"
				return out
			}
			rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
			pos = next + 10 + rdlen
			if pos > len(msg) {
				out.Status = "INVALID_RESPONSE"
				return out
			}
		}
	}
	if pos != len(msg) {
		out.Status = "INVALID_RESPONSE"
		return out
	}

	rtt := float64(time.Since(start).Microseconds()) / 1000
	out.RTTMS = &rtt
	out.RCode = rcodeName(d.RCode)
	out.Answers = binary.BigEndian.Uint16(msg[6:8])
	out.Status = "DNS_ERROR"
	if d.RCode == 0 {
		out.Status = "NOERROR"
	} else if d.RCode == 3 {
		out.Status = "NXDOMAIN"
	}
	return out
}
func f10BenchSummarize(r *f10BenchResult) {
	var v []float64
	sum := 0.0
	for _, s := range r.Samples {
		if s.Status == "NOERROR" && s.RTTMS != nil {
			v = append(v, *s.RTTMS)
			sum += *s.RTTMS
		}
	}
	r.ValidReplies = len(v)
	if len(v) == 0 {
		return
	}
	sort.Float64s(v)
	min, avg, p95, max := v[0], sum/float64(len(v)), v[(95*len(v)+99)/100-1], v[len(v)-1]
	r.Min = &min
	r.Avg = &avg
	r.P95 = &p95
	r.Max = &max
}
func (s *dnsModuleServer) handleF10Benchmark(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		s.writeJSON(w, 405, map[string]string{"error": "POST required"})
		return
	}
	if !s.requireMutationHeader(w, r) {
		return
	}
	defer r.Body.Close()
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	var req f10BenchRequest
	var extra any
	if d.Decode(&req) != nil || d.Decode(&extra) != io.EOF {
		s.writeJSON(w, 400, map[string]string{"error": "INVALID_BENCHMARK_REQUEST"})
		return
	}
	select {
	case f10BenchmarkSlot <- struct{}{}:
		defer func() { <-f10BenchmarkSlot }()
	default:
		s.writeJSON(w, 429, map[string]string{"error": "BENCHMARK_BUSY"})
		return
	}
	var endpoint string
	var routeEvidence *f10BenchRouteObservation
	var ok bool
	path := ""
	switch req.Kind {
	case "native":
		endpoint, routeEvidence, ok = s.store.f10NativeEndpointEvidence(req, time.Now())
		path = "native_loopback_proxy"
	case "plain":
		endpoint, ok = f10PlainEndpoint(req)
		path = "router_unmarked_direct"
	}
	if !ok {
		s.writeJSON(w, 409, map[string]string{"error": "CURRENT_RESOLVER_NOT_ELIGIBLE"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	out := f10BenchResult{RouteObservation: routeEvidence, Path: path, Endpoint: endpoint, Profile: req.Profile, Started: time.Now().UTC(), Domain: f10BenchDomain, Samples: []f10BenchSample{}}
	for i := 0; i < 3; i++ {
		for _, qtype := range []uint16{1, 28} {
			if ctx.Err() != nil {
				break
			}
			if req.Kind == "native" {
				if current, ev, ok := s.store.f10NativeEndpointEvidence(req, time.Now()); !ok || current != endpoint || !f10SameObservedRoute(routeEvidence, ev) {
					s.writeJSON(w, 409, map[string]string{"error": "RESOLVER_CHANGED"})
					return
				}
			} else if current, ok := f10PlainEndpoint(req); !ok || current != endpoint {
				s.writeJSON(w, 409, map[string]string{"error": "RESOLVER_CHANGED"})
				return
			}
			out.Samples = append(out.Samples, f10BenchSampleUDP(ctx, endpoint, qtype))
		}
	}
	f10BenchSummarize(&out)
	if len(out.Samples) != 6 {
		s.writeJSON(w, 408, map[string]string{"error": "BENCHMARK_CANCELLED", "detail": fmt.Sprintf("%d/6 samples", len(out.Samples))})
		return
	}
	s.writeJSON(w, 200, out)
}

func f10SameObservedRoute(a, b *f10BenchRouteObservation) bool {
	return a != nil && b != nil && a.PolicyMark == b.PolicyMark && a.PolicyTable == b.PolicyTable && a.LinuxInterface == b.LinuxInterface && a.IPv4DefaultObserved == b.IPv4DefaultObserved
}

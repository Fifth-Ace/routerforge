package lite

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
)

var f10NAT64Slot = make(chan struct{}, 1)

type f10NAT64Result struct {
	Revision           string   `json:"revision"`
	Prefix             string   `json:"prefix"`
	Listener           string   `json:"listener"`
	IPv6Listener       bool     `json:"ipv6_listener"`
	IPv6LocalQuery     string   `json:"ipv6_local_query"`
	IPv6LocalEndpoint  string   `json:"ipv6_local_endpoint,omitempty"`
	DNS64Enabled       bool     `json:"dns64_enabled"`
	ACLIPv6            []string `json:"acl_ipv6"`
	GateCoverage       any      `json:"gate_coverage"`
	IPv4Query          string   `json:"ipv4_query"`
	IPv6Query          string   `json:"ipv6_query"`
	PrefixMatch        bool     `json:"prefix_match"`
	DNS64WellKnownIPv4 bool     `json:"dns64_well_known_ipv4"`
	TestAddress        string   `json:"test_address"`
	TCP                string   `json:"tcp"`
	TLS                string   `json:"tls"`
	Scope              string   `json:"scope"`
	ChangesApplied     bool     `json:"changes_applied"`
}

func f10EmbedV4(prefix netip.Prefix, addr netip.Addr) (netip.Addr, bool) {
	if !prefix.IsValid() || !prefix.Addr().Is6() || prefix.Addr().Is4In6() || prefix.Bits() != 96 || !prefix.Addr().IsGlobalUnicast() || !addr.Is4() {
		return netip.Addr{}, false
	}
	b := prefix.Masked().Addr().As16()
	v4 := addr.As4()
	copy(b[12:], v4[:])
	return netip.AddrFrom16(b), true
}
func f10NAT64DNS(ctx context.Context, listener string, qtype uint16) (*dns.Msg, string) {
	q := new(dns.Msg)
	q.SetQuestion("ipv4only.arpa.", qtype)
	attempt, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	c := &dns.Client{Net: "udp", Timeout: 1500 * time.Millisecond}
	a, _, err := c.ExchangeContext(attempt, q, listener)
	if err != nil {
		return nil, "NO_REPLY"
	}
	if p28ResponseValid(q, a) != nil || a.Truncated {
		return nil, "INVALID_REPLY"
	}
	return a, dns.RcodeToString[a.Rcode]
}
func f10WellKnownIPv4(a *dns.Msg) bool {
	if a == nil || a.Rcode != dns.RcodeSuccess {
		return false
	}
	for _, rr := range a.Answer {
		if rec, ok := rr.(*dns.A); ok && strings.EqualFold(rec.Hdr.Name, "ipv4only.arpa.") {
			if rec.A.Equal(net.ParseIP("192.0.0.170")) || rec.A.Equal(net.ParseIP("192.0.0.171")) {
				return true
			}
		}
	}
	return false
}
func f10MatchingAAAA(a *dns.Msg, p netip.Prefix) bool {
	if a == nil || a.Rcode != dns.RcodeSuccess {
		return false
	}
	x, xok := f10EmbedV4(p, netip.MustParseAddr("192.0.0.170"))
	y, yok := f10EmbedV4(p, netip.MustParseAddr("192.0.0.171"))
	if !xok || !yok {
		return false
	}
	for _, rr := range a.Answer {
		if rec, ok := rr.(*dns.AAAA); ok && strings.EqualFold(rec.Hdr.Name, "ipv4only.arpa.") {
			if ip, ok := netip.AddrFromSlice(rec.AAAA); ok && (ip == x || ip == y) {
				return true
			}
		}
	}
	return false
}
func (m *Manager) serveF10NAT64(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		jsonResponse(w, 405, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		Operation string `json:"operation"`
	}
	if mutation(r, &req) != nil || req.Operation != "check" {
		jsonResponse(w, 400, map[string]string{"error": "INVALID_NAT64_CHECK"})
		return
	}
	select {
	case f10NAT64Slot <- struct{}{}:
		defer func() { <-f10NAT64Slot }()
	default:
		jsonResponse(w, 429, map[string]string{"error": "NAT64_CHECK_BUSY"})
		return
	}
	m.mu.Lock()
	active := m.engine != nil && !m.maintenance
	rev := m.revision
	var svc *dr.ServiceConfig
	var dual bool
	out := f10NAT64Result{Scope: "router_origin_only", ACLIPv6: []string{}, TCP: "NOT_RUN", TLS: "NOT_RUN", IPv4Query: "NOT_RUN", IPv6Query: "NOT_RUN", IPv6LocalQuery: "NOT_CONFIGURED", Revision: rev}
	if active {
		svc = m.applied.Service
		dual = m.engine.listenV6
		for _, p := range m.engine.allowed {
			if p != nil && p.IP.To4() == nil {
				out.ACLIPv6 = append(out.ACLIPv6, p.String())
			}
		}
	}
	if m.Gate != nil {
		out.GateCoverage = m.Gate.Status()["coverage"]
	}
	m.mu.Unlock()
	if !active || rev == "" || svc == nil || strings.Trim(r.Header.Get("If-Match"), "\"") != rev {
		jsonResponse(w, 409, map[string]string{"error": "EXACT_ACTIVE_DNS_REVISION_REQUIRED"})
		return
	}
	out.Listener = svc.Listen
	host, port, _ := net.SplitHostPort(svc.Listen)
	ip := net.ParseIP(host)
	out.IPv6Listener = dual || ip != nil && ip.To4() == nil
	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()
	if out.IPv6Listener {
		endpoint := svc.Listen
		if dual {
			endpoint = net.JoinHostPort("::1", port)
		}
		out.IPv6LocalEndpoint = endpoint
		_, out.IPv6LocalQuery = f10NAT64DNS(ctx, endpoint, dns.TypeAAAA)
	}
	out.DNS64Enabled = svc.DNS64 != nil && svc.DNS64.Enabled
	if out.DNS64Enabled {
		prefix, err := netip.ParsePrefix(svc.DNS64.Prefix)
		target, ok := f10EmbedV4(prefix, netip.MustParseAddr("1.1.1.1"))
		if err != nil || !ok {
			jsonResponse(w, 422, map[string]string{"error": "INVALID_NAT64_PREFIX"})
			return
		}
		out.Prefix = prefix.String()
		out.TestAddress = net.JoinHostPort(target.String(), "443")
		a, as := f10NAT64DNS(ctx, svc.Listen, dns.TypeA)
		aaaa, aaaas := f10NAT64DNS(ctx, svc.Listen, dns.TypeAAAA)
		out.IPv4Query = as
		out.IPv6Query = aaaas
		out.DNS64WellKnownIPv4 = f10WellKnownIPv4(a)
		out.PrefixMatch = f10MatchingAAAA(aaaa, prefix)
		// Fixed public IPv4 target translated through the applied /96. No request
		// parameter can supply another destination. Verify the TLS identity normally.
		attempt, stop := context.WithTimeout(ctx, 3500*time.Millisecond)
		defer stop()
		conn, err := (&net.Dialer{}).DialContext(attempt, "tcp6", out.TestAddress)
		if err != nil {
			out.TCP = "FAILED"
		} else {
			out.TCP = "CONNECTED"
			defer conn.Close()
			deadline, _ := attempt.Deadline()
			_ = conn.SetDeadline(deadline)
			client := tls.Client(conn, &tls.Config{ServerName: "cloudflare-dns.com", MinVersion: tls.VersionTLS12})
			if err := client.HandshakeContext(attempt); err != nil {
				out.TLS = "FAILED"
			} else {
				out.TLS = "VERIFIED"
			}
			_ = client.Close()
		}
	}
	m.mu.Lock()
	same := m.engine != nil && !m.maintenance && m.revision == rev
	m.mu.Unlock()
	if !same {
		jsonResponse(w, 409, map[string]string{"error": "APPLIED_REVISION_CHANGED"})
		return
	}
	jsonResponse(w, 200, out)
}

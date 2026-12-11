package lite

import (
	"github.com/AdguardTeam/dnsproxy/upstream"
	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
	"sync/atomic"
	"testing"
	"time"
)

func TestF10AppliedFilterBeforeForwarding(t *testing.T) {
	var calls atomic.Int32
	addr := dnsFixture(t, "F10", &calls)
	cfg := fixtureConfig(t)
	cfg.Service.DomainFilter = &dr.F10FilterConfig{Enabled: true, Rules: []dr.F10FilterRule{{Action: "block", Domain: "blocked.example.org", Match: "suffix"}, {Action: "allow", Domain: "ok.blocked.example.org", Match: "exact"}, {Action: "block", Domain: "expired.example.org", Match: "exact", ExpiresAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)}}}
	e := startFixture(t, cfg, func(_ dr.Upstream) (upstream.Upstream, error) {
		return upstream.AddressToUpstream(addr, &upstream.Options{Timeout: time.Second})
	})
	_ = e
	before := calls.Load()
	if a := ask(t, cfg.Service.Listen, "udp", "blocked.example.org"); a.Rcode != dns.RcodeRefused {
		t.Fatal(a.Rcode)
	}
	if calls.Load() != before {
		t.Fatal("blocked request reached upstream")
	}
	for _, name := range []string{"ok.blocked.example.org", "expired.example.org"} {
		if a := ask(t, cfg.Service.Listen, "udp", name); a.Rcode != dns.RcodeSuccess {
			t.Fatal(name, a.Rcode)
		}
	}
	if calls.Load() <= before {
		t.Fatal("allow or expiry failed")
	}
}
func TestF10WirePrivacy(t *testing.T) {
	bits := 16
	e := &Engine{cfg: dr.Config{Service: &dr.ServiceConfig{Privacy: &dr.DNSPrivacyConfig{Enabled: true, ECSMode: "fixed", ECSAddress: "203.0.113.8", ECSPrefixBits: &bits}, ReverseDNS: &dr.DNSReverseConfig{Enabled: true, ScopeCIDRs: []string{"192.168.1.0/24"}}}}}
	q := new(dns.Msg)
	q.SetQuestion("example.org.", dns.TypeA)
	a := e.upstreamRequestP30(q)
	opt := a.IsEdns0()
	if opt == nil || len(opt.Option) != 1 {
		t.Fatal("missing ECS")
	}
	ecs, ok := opt.Option[0].(*dns.EDNS0_SUBNET)
	if !ok || ecs.SourceNetmask != 16 || ecs.Address.String() != "203.0.0.0" || q.IsEdns0() != nil {
		t.Fatal(ecs)
	}
	for _, tc := range []struct {
		ip   string
		want bool
	}{{"192.168.1.20", true}, {"192.168.2.20", false}} {
		name, err := dns.ReverseAddr(tc.ip)
		if err != nil {
			t.Fatal(err)
		}
		q.SetQuestion(name, dns.TypePTR)
		if e.customReverseP31(q) != tc.want {
			t.Fatal(tc)
		}
	}
}

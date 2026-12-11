package dnsrouter

import (
	"fmt"
	"testing"
	"time"
)

func f10FilterFixture() Config {
	return Config{SchemaVersion: SchemaVersion, Upstreams: []Upstream{{ID: "main", Transport: "udp", Address: "192.0.2.1:53"}}, Service: &ServiceConfig{Listen: "127.0.0.1:55358", DefaultUpstream: "main", AllowedNetworks: []string{"127.0.0.0/8"}, DomainFilter: &F10FilterConfig{Enabled: true}}}
}
func TestF10FilterPrecedenceExpiryAndList(t *testing.T) {
	cfg := f10FilterFixture()
	cfg.Lists = []DomainList{{ID: "ads", Name: "Ads", Kind: "paste", Match: "suffix", Upstream: "main"}}
	cfg.Rules = []Rule{{ID: "r", Domain: "example.org", Match: "suffix", Upstream: "main", ListID: "ads"}}
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	cfg.Service.DomainFilter.Rules = []F10FilterRule{{Action: "block", ListID: "ads"}, {Action: "allow", Domain: "ok.example.org", Match: "exact", ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)}, {Action: "allow", Domain: "tie.example.org", Match: "suffix"}, {Action: "block", Domain: "tie.example.org", Match: "suffix"}}
	e, err := Compile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, action string
		at           time.Time
	}{{"example.org", "block", now}, {"x.example.org", "block", now}, {"ok.example.org", "allow", now}, {"ok.example.org", "block", now.Add(time.Hour)}, {"x.ok.example.org", "block", now}, {"tie.example.org", "allow", now}, {"rf.home.arpa", "allow", now}, {"my.keenetic.net", "allow", now}, {"localhost", "allow", now}} {
		if got := e.EvaluateDomainFilterF10(tc.name, tc.at); got.Action != tc.action {
			t.Fatalf("%s: %+v", tc.name, got)
		}
	}
	if got, err := e.EvaluateClientDNSQuestion("example.org", ""); err != nil || got.Upstream != "main" {
		t.Fatal(got, err)
	}
	cfg.Lists = nil
	cfg.Rules = nil
	if _, err := Compile(cfg); err == nil {
		t.Fatal("dangling list accepted")
	}
}
func TestF10FilterLimitsAndProtected(t *testing.T) {
	for _, rule := range []F10FilterRule{{Action: "block", Domain: "home.arpa", Match: "suffix"}, {Action: "block", Domain: "my.keenetic.net", Match: "exact"}, {Action: "block", Domain: "example.org", Match: "suffix", ExpiresAt: "tomorrow"}, {Action: "block", Domain: "example.org", Match: "wildcard"}, {Action: "bad", Domain: "example.org", Match: "exact"}} {
		c := f10FilterFixture()
		c.Service.DomainFilter.Rules = []F10FilterRule{rule}
		if _, err := Compile(c); err == nil {
			t.Fatalf("accepted %+v", rule)
		}
	}
}
func BenchmarkF10Filter10k(b *testing.B) {
	c := f10FilterFixture()
	c.Lists = []DomainList{{ID: "bulk", Name: "Bulk", Kind: "paste", Match: "suffix", Upstream: "main"}}
	c.Service.DomainFilter.Rules = []F10FilterRule{{Action: "block", ListID: "bulk"}}
	for i := 0; i < F10MaxFilterDomains; i++ {
		c.Rules = append(c.Rules, Rule{ID: fmt.Sprintf("r%d", i), Domain: fmt.Sprintf("d%d.example.org", i), Match: "suffix", Upstream: "main", ListID: "bulk"})
	}
	e, err := Compile(c)
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if e.EvaluateDomainFilterF10("www.d9999.example.org", now).Action != "block" {
			b.Fatal("miss")
		}
	}
}

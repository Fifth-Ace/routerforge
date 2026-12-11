package dnsrouter

import (
	"net/netip"
	"testing"
)

func TestF10PrivacyScope(t *testing.T) {
	n := 16
	p := &DNSPrivacyConfig{Enabled: true, ECSMode: "fixed", ECSAddress: "203.0.113.1", ECSPrefixBits: &n}
	if err := validateF10ECS(p); err != nil {
		t.Fatal(err)
	}
	n = 25
	if validateF10ECS(p) == nil {
		t.Fatal("oversized prefix")
	}
	n = 0
	p.ECSMode = "strip"
	if validateF10ECS(p) == nil {
		t.Fatal("prefix in strip mode")
	}
	r := &DNSReverseConfig{Enabled: true, ScopeCIDRs: []string{"192.168.1.0/24", "fd12::/64"}}
	if err := validateF10Reverse(r); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ip   string
		want bool
	}{{"192.168.1.5", true}, {"192.168.2.5", false}, {"fd12::1", true}, {"8.8.8.8", false}, {"fe80::1", false}} {
		if F10ReverseMatches(r, netip.MustParseAddr(tc.ip)) != tc.want {
			t.Fatal(tc)
		}
	}
	r.ScopeCIDRs = []string{"0.0.0.0/0"}
	if validateF10Reverse(r) == nil {
		t.Fatal("public scope accepted")
	}
}

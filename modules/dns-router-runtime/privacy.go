package dnsrouter

import (
	"fmt"
	"net/netip"
)

func validateF10ECS(p *DNSPrivacyConfig) error {
	if p == nil || p.ECSPrefixBits == nil {
		return nil
	}
	if !p.Enabled || p.ECSMode != "fixed" {
		return fmt.Errorf("F10 ECS prefix requires enabled fixed ECS")
	}
	ip, err := netip.ParseAddr(p.ECSAddress)
	if err != nil || ip.Is4In6() || ip.Zone() != "" {
		return fmt.Errorf("invalid F10 ECS IP")
	}
	max := 56
	if ip.Is4() {
		max = 24
	}
	if *p.ECSPrefixBits < 0 || *p.ECSPrefixBits > max {
		return fmt.Errorf("F10 ECS prefix must be 0..%d", max)
	}
	return nil
}
func validateF10Reverse(p *DNSReverseConfig) error {
	if p == nil || len(p.ScopeCIDRs) == 0 {
		return nil
	}
	if !p.Enabled || len(p.ScopeCIDRs) > 16 {
		return fmt.Errorf("F10 reverse scope requires enabled PTR and at most 16 CIDRs")
	}
	parents := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("::1/128")}
	seen := map[netip.Prefix]bool{}
	for _, raw := range p.ScopeCIDRs {
		v, err := netip.ParsePrefix(raw)
		if err != nil || v != v.Masked() || seen[v] || v.Addr().Is4In6() {
			return fmt.Errorf("invalid or duplicate F10 reverse scope")
		}
		seen[v] = true
		ok := false
		for _, parent := range parents {
			if parent.Bits() <= v.Bits() && parent.Contains(v.Addr()) {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("F10 reverse scope must be within private/loopback networks")
		}
	}
	return nil
}
func F10ReverseMatches(p *DNSReverseConfig, ip netip.Addr) bool {
	if p == nil || !p.Enabled || !ip.IsValid() || ip.Is4In6() || !(ip.IsPrivate() || ip.IsLoopback()) {
		return false
	}
	if len(p.ScopeCIDRs) == 0 {
		return true
	}
	for _, raw := range p.ScopeCIDRs {
		if v, err := netip.ParsePrefix(raw); err == nil && v.Contains(ip) {
			return true
		}
	}
	return false
}

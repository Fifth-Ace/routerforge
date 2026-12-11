package lite

import (
	"github.com/miekg/dns"
	"net"
	"net/netip"
	"testing"
)

func TestF10NAT64Evidence(t *testing.T) {
	p := netip.MustParsePrefix("64:ff9b::/96")
	addr, ok := f10EmbedV4(p, netip.MustParseAddr("1.1.1.1"))
	if !ok || addr.String() != "64:ff9b::101:101" {
		t.Fatal(addr, ok)
	}
	if _, ok := f10EmbedV4(netip.MustParsePrefix("fe80::/96"), netip.MustParseAddr("1.1.1.1")); ok {
		t.Fatal("link local accepted")
	}
	a := &dns.Msg{Answer: []dns.RR{&dns.AAAA{Hdr: dns.RR_Header{Name: "ipv4only.arpa.", Rrtype: dns.TypeAAAA}, AAAA: net.ParseIP("64:ff9b::c000:aa")}}}
	if !f10MatchingAAAA(a, p) {
		t.Fatal("matching AAAA missed")
	}
	if f10MatchingAAAA(a, netip.MustParsePrefix("fd12::/96")) {
		t.Fatal("wrong prefix accepted")
	}
}

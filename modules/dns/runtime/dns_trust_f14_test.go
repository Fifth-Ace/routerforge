package main

import "testing"

func TestF14NativeSPKIReadbackCaseSensitive(t *testing.T) {
	a := map[string]any{"url": "https://dns.example.com/dns-query", "format": "dnsm", "spki": "Abcd"}
	b := map[string]any{"url": "https://dns.example.com/dns-query", "format": "dnsm", "spki": "abcd"}
	x := canonicalProtocolEntries("DoH", []map[string]any{a})
	y := canonicalProtocolEntries("DoH", []map[string]any{b})
	if len(x) != 1 || len(y) != 1 || x[0] == y[0] {
		t.Fatal("SPKI readback must preserve Base64 case")
	}
}

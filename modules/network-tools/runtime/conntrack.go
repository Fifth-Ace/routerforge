package main

import (
	"os"
	"strconv"
	"strings"
)

// Unknown is nil, not zero and not the size of a bounded flow sample.
func conntrackCountF12() *int {
	b, e := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_count")
	if e != nil {
		return nil
	}
	return parseConntrackCountF12(string(b))
}
func parseConntrackCountF12(raw string) *int {
	v, e := strconv.Atoi(strings.TrimSpace(raw))
	if e != nil || v < 0 {
		return nil
	}
	return &v
}

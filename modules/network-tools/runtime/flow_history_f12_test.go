package main

import (
	"testing"
	"time"
)

func TestF12FlowHistory(t *testing.T) {
	var h f12FlowHistory
	now := time.Unix(1000, 0)
	rows := []flowExplorerEntry{{Protocol: "TCP"}, {Protocol: "UDP"}}
	v := h.record(now, rows, "/proc/net/nf_conntrack", flowExplorerFilter{}, flowExplorerMaxLimit)
	if len(v) != 1 || v[0].TCP != 1 || v[0].UDP != 1 {
		t.Fatal(v)
	}
	if len(h.record(now.Add(time.Minute), rows, "/proc/net/nf_conntrack", flowExplorerFilter{Source: "1.2.3.4"}, flowExplorerMaxLimit)) != 1 {
		t.Fatal("filtered sample retained")
	}
	for i := 1; i < 100; i++ {
		h.record(now.Add(time.Duration(i)*15*time.Second), rows, "/proc/net/nf_conntrack", flowExplorerFilter{}, flowExplorerMaxLimit)
	}
	if len(h.rows) != 64 {
		t.Fatal(len(h.rows))
	}
	if len(h.record(now.Add(2*time.Hour), nil, "unavailable", flowExplorerFilter{}, flowExplorerMaxLimit)) != 0 {
		t.Fatal("stale history")
	}
}

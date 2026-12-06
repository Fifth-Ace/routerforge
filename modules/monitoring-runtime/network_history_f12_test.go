package main

import (
	"testing"
	"time"
)

func TestF12NetworkHistory(t *testing.T) {
	var h f12NetworkHistory
	now := time.Unix(1800, 0)
	ids := map[string]string{"eth0": "1|a"}
	c := map[string]netCounters{"eth0": {RXBytes: 100}}
	h.observe(now, c, ids, 0, 100, true, []string{"eth0 via 1.2.3.4 metric 0"}, true)
	c["eth0"] = netCounters{RXBytes: 250, RXErrors: 3}
	h.observe(now.Add(15*time.Second), c, ids, 25, 100, true, []string{}, true)
	p := h.view("eth0", now.Add(15*time.Second))["points"].([]f12NetPoint)
	if len(p) != 1 || p[0].RXBPS != 10 || p[0].Errors != 3 || p[0].Seconds != 15 {
		t.Fatal(p)
	}
	c["eth0"] = netCounters{RXBytes: 550, RXErrors: 4}
	h.observe(now.Add(30*time.Second), c, ids, 30, 100, true, nil, false)
	p = h.view("eth0", now.Add(30*time.Second))["points"].([]f12NetPoint)
	if len(p) != 1 || p[0].RXBPS != 15 || p[0].Errors != 4 {
		t.Fatal(p)
	}
	if len(h.routes) != 2 || len(h.conntrack) != 1 {
		t.Fatal(h.routes, h.conntrack)
	}
	ids["eth0"] = "2|b"
	h.observe(now.Add(45*time.Second), c, ids, 0, 0, false, nil, false)
	if len(h.states["eth0"].Points) != 0 {
		t.Fatal("identity reset failed")
	}
	h.observe(now.Add(60*time.Second), nil, nil, 0, 0, false, nil, false)
	if len(h.states) != 0 {
		t.Fatal("stale interface")
	}
}

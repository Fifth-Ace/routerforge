package main

import (
	"sync"
	"time"
)

// Aggregate unfiltered bounded samples only. No addresses, payload, marks or process names retained.
type f12FlowSample struct {
	At         time.Time `json:"at"`
	Count      int       `json:"sample_count"`
	TCP        int       `json:"tcp"`
	UDP        int       `json:"udp"`
	NAT        int       `json:"nat"`
	Attributed int       `json:"attributed"`
}
type f12FlowHistory struct {
	mu   sync.Mutex
	rows []f12FlowSample
}

var flowHistoryF12 f12FlowHistory

func (h *f12FlowHistory) record(now time.Time, entries []flowExplorerEntry, source string, filter flowExplorerFilter, limit int) []f12FlowSample {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := []f12FlowSample{}
	for _, r := range h.rows {
		if !r.At.Before(now.Add(-time.Hour)) && !r.At.After(now) {
			p = append(p, r)
		}
	}
	h.rows = p
	if filter.Protocol == "" && filter.Source == "" && filter.Destination == "" && source != "unavailable" && limit == flowExplorerMaxLimit && (len(p) == 0 || now.Sub(p[len(p)-1].At) >= 15*time.Second) {
		v := f12FlowSample{At: now, Count: len(entries)}
		for _, e := range entries {
			switch e.Protocol {
			case "TCP", "tcp":
				v.TCP++
			case "UDP", "udp":
				v.UDP++
			}
			if e.NAT.Detected {
				v.NAT++
			}
			if e.Socket.Available {
				v.Attributed++
			}
		}
		h.rows = append(h.rows, v)
		if len(h.rows) > 64 {
			h.rows = h.rows[len(h.rows)-64:]
		}
	}
	return append([]f12FlowSample{}, h.rows...)
}

package main

import (
	"encoding/json"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"testing"
	"time"
)

func TestF10DNSEventsBaselineAndDedup(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	var observer dnsF10EventObserver
	var rows []platformevents.Event
	emit := func(e platformevents.Event) { rows = append(rows, e) }
	snapshot := func(count uint64, state string, at time.Time) []byte {
		b, _ := json.Marshal(map[string]any{"active": true, "epoch": now.Add(-time.Hour), "failure_fallbacks": count, "lists": []any{map[string]any{"list_id": "private-list", "state": state, "completed_at": at}}})
		return b
	}
	observer.observe(snapshot(10, "SAVED", now.Add(-time.Minute)), now, emit)
	if len(rows) != 0 {
		t.Fatal("baseline emitted")
	}
	next := now.Add(time.Minute)
	b := snapshot(12, "FETCH_FAILED", now.Add(time.Second))
	observer.observe(b, next, emit)
	observer.observe(b, next.Add(time.Second), emit)
	if len(rows) != 2 || rows[0].Type != "dns.fallback.observed" || rows[1].Type != "dns.list.refresh_failed" || rows[1].ObjectID == "private-list" {
		t.Fatalf("%+v", rows)
	}
	observer.observe(snapshot(12, "UNCHANGED", next.Add(2*time.Second)), next.Add(time.Minute), emit)
	if len(rows) != 2 {
		t.Fatal("unchanged emitted")
	}
}

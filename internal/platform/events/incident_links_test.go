package events

import (
	"testing"
	"time"
)

func TestWave3IncidentLinks(t *testing.T) {
	l := NewIncidentLinks()
	now := time.Unix(1000, 0)
	event := func(typ string, sec int) Event {
		return Event{Time: now.Add(time.Duration(sec) * time.Second), Component: "network", ObjectID: "eth0", Type: typ}
	}
	a := l.Link(event("device.network.down", 0))
	if a.IncidentID == "" {
		t.Fatal("missing identity")
	}
	b := l.Link(event("device.network.missing", 1))
	if b.IncidentID != a.IncidentID {
		t.Fatal("split episode")
	}
	old := l.Link(event("device.network.recovered", -1))
	if old.IncidentID != "" {
		t.Fatal("old observation")
	}
	c := l.Link(event("device.network.recovered", 2))
	if c.IncidentID != a.IncidentID {
		t.Fatal("recovery mismatch")
	}
	d := l.Link(event("device.network.down", 3))
	if d.IncidentID == "" || d.IncidentID == a.IncidentID {
		t.Fatal("reused identity")
	}
	if l.Link(event("device.watchdog.recovered", 3)).IncidentID != "" {
		t.Fatal("false episode")
	}
	x := l.Link(Event{Time: now, Component: "admin-service", ObjectID: "x", Type: "service.action.failed", TransactionID: "tx"})
	y := l.Link(Event{Time: now, Component: "admin-service", Type: "transaction.failed", TransactionID: "tx"})
	if x.IncidentID == "" || x.IncidentID != y.IncidentID {
		t.Fatal("transaction split")
	}
}

package events

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestAlertRulesLifecycle(t *testing.T) {
	cfg := DefaultAlertRules()
	r := cfg.Rules["cpu"]
	r.Enabled = true
	r.DelaySeconds = 30
	r.RecoverySeconds = 15
	cfg.Rules["cpu"] = r
	ring := NewRing(32)
	a, e := NewAlertRules(cfg, ring.Add)
	if e != nil {
		t.Fatal(e)
	}
	base := time.Unix(10000, 0)
	sample := func(sec int, v float64) {
		a.Observe("cpu", base.Add(time.Duration(sec)*time.Second), []AlertSample{{Key: "cpu", Label: "CPU", Value: v}})
	}
	row := func(sec int) AlertEpisode { return a.Snapshot(base.Add(time.Duration(sec) * time.Second)).Episodes[0] }
	sample(0, 85)
	sample(15, 85)
	if row(15).State != "pending" || ring.Len() != 0 {
		t.Fatal(row(15))
	}
	sample(30, 85)
	id := row(30).ID
	if id == "" || !row(30).Since.Equal(base) {
		t.Fatal(row(30))
	}
	if !a.Acknowledge(id, base.Add(31*time.Second)) || !a.Acknowledge(id, base.Add(32*time.Second)) || ring.Len() != 2 {
		t.Fatal("ack not idempotent")
	}
	sample(45, 98)
	sample(60, 98)
	sample(75, 98)
	if row(75).ID != id || row(75).Severity != Critical || row(75).AcknowledgedAt == nil || !row(75).Since.Equal(base) {
		t.Fatal(row(75))
	}
	sample(90, 92)
	if row(90).Severity != Critical {
		t.Fatal("hysteresis failed")
	}
	sample(105, 70)
	sample(120, 70)
	if row(120).ID != "" || a.Acknowledge(id, base.Add(121*time.Second)) {
		t.Fatal("not resolved")
	}
	sample(135, 85)
	sample(150, 85)
	sample(165, 85)
	if row(165).ID == id || row(165).ID == "" || row(165).AcknowledgedAt != nil {
		t.Fatal("episode identity reused")
	}
	got := ring.Snapshot(0)
	if len(got) != 5 || got[3].Type != "alert.resolved" || !got[3].Recovery || got[0].IncidentID != id {
		t.Fatal(got)
	}
}
func TestAlertMissingAndSettings(t *testing.T) {
	cfg := DefaultAlertRules()
	ring := NewRing(10)
	a, _ := NewAlertRules(cfg, ring.Add)
	base := time.Unix(1000, 0)
	a.Observe("storage", base, []AlertSample{{Key: "/opt", Label: "/opt", Value: 90}})
	id := a.Snapshot(base).Episodes[0].ID
	a.Observe("storage", base.Add(time.Minute), nil)
	s := a.Snapshot(base.Add(time.Minute))
	if s.Episodes[0].ID != id || s.Episodes[0].Freshness != "unknown" || s.Coverage["storage"] != "unknown" || ring.Len() != 1 {
		t.Fatal(s)
	}
	if a.Snapshot(base.Add(3 * time.Minute)).Episodes[0].Freshness != "stale" {
		t.Fatal("freshness")
	}
	next := s.Config
	r := next.Rules["storage"]
	r.Enabled = false
	next.Rules["storage"] = r
	if a.Replace(next, base, func(AlertRulesConfig) error { return errors.New("disk") }) == nil || !a.Enabled("storage") {
		t.Fatal("failed save committed")
	}
	if err := a.Replace(next, base, func(c AlertRulesConfig) error {
		if c.Revision != 2 {
			t.Fatal(c)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if a.Enabled("storage") || a.Acknowledge(id, base) || ring.Snapshot(1)[0].Type != "alert.retired" || ring.Snapshot(1)[0].Recovery {
		t.Fatal("retire is not recovery")
	}
	if a.Replace(next, base, func(AlertRulesConfig) error { return nil }) == nil {
		t.Fatal("stale revision")
	}
}
func TestAlertGapAndCapacityConcurrent(t *testing.T) {
	c := DefaultAlertRules()
	r := c.Rules["cpu"]
	r.Enabled = true
	c.Rules["cpu"] = r
	a, _ := NewAlertRules(c, nil)
	now := time.Unix(2000, 0)
	a.Observe("cpu", now, []AlertSample{{Key: "cpu", Label: "CPU", Value: 90}})
	a.Observe("cpu", now.Add(time.Minute), []AlertSample{{Key: "cpu", Label: "CPU", Value: 90}})
	if a.Snapshot(now.Add(time.Minute)).Episodes[0].ID != "" {
		t.Fatal("gap counted")
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); a.Snapshot(now); a.Enabled("cpu") }()
	}
	wg.Wait()
	samples := []AlertSample{}
	for i := 0; i < 200; i++ {
		samples = append(samples, AlertSample{Key: string(rune(1000 + i)), Label: "disk", Value: 90})
	}
	a.Observe("storage", now, samples)
	s := a.Snapshot(now)
	if len(s.Episodes) != AlertRuleCapacity || !s.Overflow {
		t.Fatal("capacity", len(s.Episodes))
	}
}

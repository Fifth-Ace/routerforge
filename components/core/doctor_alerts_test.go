package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func doctorRoundFixture(t *testing.T, at time.Time, local, remote string) doctorAlertRound {
	t.Helper()
	round := at.Add(-time.Second).Format(time.RFC3339Nano)
	const target = "0123456789abcdef01234567"
	raw := fmt.Sprintf(`{"config":{"notify":true,"intervalSec":300,"observers":[{"connectionId":"remote"}]},"targets":[{"id":"%s","spec":"tls://example.org:443"}],"roundId":%q,"completedAt":%q,"catalogueETag":"fixture","progress":2,"total":2,"cells":[{"targetId":"%s","observerId":"local","history":[{"roundId":%q,"status":%q,"finishedAt":%q}]},{"targetId":"%s","observerId":"remote","history":[{"roundId":%q,"status":%q,"finishedAt":%q}]}]}`, target, round, at.Format(time.RFC3339Nano), target, round, local, at.Format(time.RFC3339Nano), target, round, remote, at.Format(time.RFC3339Nano))
	var v doctorAlertRound
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDoctorDifferenceTransitions(t *testing.T) {
	now := time.Now().UTC()
	d := doctorAlertTracker{incidents: map[string]doctorIncident{}, started: now.Add(-time.Minute)}
	v := doctorRoundFixture(t, now, "down", "up")
	events := d.accept(v, now)
	if len(events) != 1 || events[0].Type != "network-doctor.divergence" || events[0].Context["notify"] != true || events[0].IncidentID == "" {
		t.Fatalf("opening: %+v", events)
	}
	id := events[0].IncidentID
	if len(d.accept(v, now)) != 0 {
		t.Fatal("duplicate round emitted")
	}
	now = now.Add(time.Minute)
	v = doctorRoundFixture(t, now, "observer-error", "up")
	if len(d.accept(v, now)) != 0 {
		t.Fatal("observer failure emitted")
	}
	now = now.Add(time.Minute)
	v = doctorRoundFixture(t, now, "down", "down")
	if len(d.accept(v, now)) != 0 {
		t.Fatal("all down treated as recovery")
	}
	now = now.Add(time.Minute)
	v = doctorRoundFixture(t, now, "up", "up")
	v.Progress = 1
	if len(d.accept(v, now)) != 0 {
		t.Fatal("partial round treated as recovery")
	}
	v.Progress = 2
	events = d.accept(v, now)
	if len(events) != 1 || !events[0].Recovery || events[0].IncidentID != id {
		t.Fatalf("recovery: %+v", events)
	}
}
func TestDoctorStaleAndUnknown(t *testing.T) {
	now := time.Now().UTC()
	d := doctorAlertTracker{incidents: map[string]doctorIncident{}, started: now.Add(-time.Minute)}
	v := doctorRoundFixture(t, now.Add(-5*time.Minute), "down", "up")
	if len(d.accept(v, now)) != 0 {
		t.Fatal("stale round emitted")
	}
	v = doctorRoundFixture(t, now, "up", "unsupported")
	if len(d.accept(v, now)) != 0 {
		t.Fatal("unsupported observer emitted")
	}
}

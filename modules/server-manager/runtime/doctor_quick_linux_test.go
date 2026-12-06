package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestConsolidationQuickNoSavedMutation(t *testing.T) {
	path := t.TempDir() + "/doctor.json"
	cfg := defaultDoctorConfig()
	cfg.Targets = []doctorSpec{{Group: "Saved", Spec: "dns://example.org"}}
	raw, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	d := newDoctor(path, nil)
	rev := d.revision
	quick := defaultDoctorConfig()
	quick.Targets = []doctorSpec{{Group: "Quick", Spec: "dns://example.net"}}
	send := func(action string, c *doctorConfig, auth bool) int {
		b, _ := json.Marshal(map[string]any{"action": action, "revision": rev, "config": c})
		r := httptest.NewRequest("POST", "/v1/network-doctor", bytes.NewReader(b))
		if auth {
			r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		}
		w := httptest.NewRecorder()
		d.action(fixed{}, w, r)
		return w.Code
	}
	if send("quick", &quick, false) != 403 {
		t.Fatal("authorization")
	}
	if send("quick", &quick, true) != 200 || !d.quickBusyLocked() {
		t.Fatal("queue")
	}
	if send("run", nil, true) != 409 || send("quick", &quick, true) != 409 {
		t.Fatal("overlapping round")
	}
	if send("quick-stop", nil, true) != 200 || d.quick.State != "stopped" {
		t.Fatal("stop")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(raw, after) || d.revision != rev || d.cfg.Targets[0].Group != "Saved" || len(d.cells) != 0 || d.roundID != "" {
		t.Fatal("saved state changed")
	}
	quick.Automatic = true
	if send("quick", &quick, true) != 400 {
		t.Fatal("automatic quick accepted")
	}
	quick.Automatic = false
	quick.Notify = true
	if send("quick", &quick, true) != 400 {
		t.Fatal("notify quick accepted")
	}
	quick.Notify = false
	quick.Targets = append(quick.Targets, quick.Targets[0])
	if send("quick", &quick, true) != 400 {
		t.Fatal("multiple quick targets")
	}
}
func TestConsolidationQuickCancelledAndStale(t *testing.T) {
	c := defaultDoctorConfig()
	c.Targets = []doctorSpec{{Group: "Quick", Spec: "dns://example.net"}}
	q, err := newDoctorQuick(fixed{}, c)
	if err != nil {
		t.Fatal(err)
	}
	d := newDoctor(t.TempDir()+"/doctor.json", nil)
	d.quick = q
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel = cancel
	q.State = "running"
	cancel()
	d.runQuick(ctx, nil, fixed{}, q)
	if q.State != "stopped" || len(q.Rows) != 0 || d.running {
		t.Fatal("cancelled quick")
	}
	q.catalogueETag = "old"
	q.Rows = []doctorResult{{doctorObserverError(q.Target, "TEST"), "remote", "Remote", time.Now().String()}}
	v := d.quickViewLocked("new", true)
	if v.Rows[0].ErrorCode != "CATALOG_CHANGED" || q.Rows[0].ErrorCode != "TEST" {
		t.Fatal("stale evidence")
	}
}

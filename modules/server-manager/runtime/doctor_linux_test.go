package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDoctorTargetNormalization(t *testing.T) {
	for _, tc := range []struct {
		input, canonical string
		port             int
	}{
		{"dns://Example.org", "dns://example.org", 0},
		{"https://Example.org/health", "https://example.org:443/health", 443},
		{"tcp://192.168.1.1:22", "tcp://192.168.1.1:22", 22},
		{"tls://[2001:4860:4860::8888]", "tls://[2001:4860:4860::8888]:443", 443},
		{"icmp://example.org", "icmp://example.org", 0},
	} {
		r, e := normalizeDoctorTarget(doctorSpec{Spec: tc.input, Group: "General"})
		if e != nil || r.Spec != tc.canonical || r.Port != tc.port || len(r.ID) != 24 {
			t.Fatalf("%s: %#v %v", tc.input, r, e)
		}
		n, e := normalizeDoctorTarget(doctorSpec{Spec: r.Spec, Group: r.Group})
		if e != nil || n != r {
			t.Fatalf("not idempotent: %#v %v", n, e)
		}
	}
	for _, s := range []string{"tcp://example.org", "https://user:pass@example.org/", "http://example.org/?token=x", "http://example.org/#x", "http://127.0.0.1/", "tcp://169.254.169.254:80", "http://100.100.100.200/", "https://example.org:65536/", "file:///etc/passwd", "dns://1.1.1.1", "icmp://example.org:443", "tls://example.org/path", "http://-invalid.example/"} {
		if _, e := normalizeDoctorTarget(doctorSpec{Spec: s, Group: "General"}); e == nil {
			t.Fatalf("accepted %s", s)
		}
	}
}
func TestDoctorConfigAndHistory(t *testing.T) {
	c := defaultDoctorConfig()
	c.Targets = []doctorSpec{{Spec: "dns://example.org", Group: "Group"}, {Spec: "dns://EXAMPLE.org", Group: "Group"}}
	if _, _, e := validateDoctorConfig(c); e == nil {
		t.Fatal("duplicate accepted")
	}
	c.Targets = c.Targets[:1]
	cfg, ts, e := validateDoctorConfig(c)
	if e != nil || len(ts) != 1 {
		t.Fatalf("%#v %v", ts, e)
	}
	raw, _ := json.Marshal(cfg)
	path := t.TempDir() + "/doctor.json"
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	d := newDoctor(path, nil)
	d.roundID = "round"
	d.revision = 2
	for i := 0; i < doctorHistoryLimit+5; i++ {
		d.append(2, "round", doctorObserver{doctorLocal, "Router"}, doctorObserverError(ts[0], "TEST"))
	}
	key := ts[0].ID + "/" + doctorLocal
	if len(d.cells[key].History) != doctorHistoryLimit {
		t.Fatal("history not bounded")
	}
	d.append(1, "round", doctorObserver{doctorLocal, "Router"}, doctorObserverError(ts[0], "OLD"))
	if d.cells[key].History[doctorHistoryLimit-1].ErrorCode != "TEST" {
		t.Fatal("old generation committed")
	}
}
func TestDoctorWireContract(t *testing.T) {
	r, e := normalizeDoctorTarget(doctorSpec{Spec: "dns://example.org", Group: "Group"})
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	latency := int64(0)
	v := doctorWire{TargetID: r.ID, Protocol: r.Protocol, StartedAt: now, FinishedAt: now, LatencyMs: &latency, Status: "up", DNSAnswers: []string{"192.0.2.1"}}
	if !validDoctorWire(v, r) {
		t.Fatal("valid DNS rejected")
	}
	v.DNSAnswers = []string{"not an IP"}
	if validDoctorWire(v, r) {
		t.Fatal("invalid address accepted")
	}
	v = doctorObserverError(r, "SSH_FAILED")
	if v.LatencyMs != nil || v.Status != "observer-error" {
		t.Fatal("observer error represented as target failure")
	}
}
func TestDoctorRemotePythonContract(t *testing.T) {
	python, e := exec.LookPath("python3")
	if e != nil {
		t.Skip("python3 unavailable")
	}
	a, _ := normalizeDoctorTarget(doctorSpec{Spec: "dns://localhost", Group: "Fixture"})
	b, _ := normalizeDoctorTarget(doctorSpec{Spec: "tcp://localhost:80", Group: "Fixture"})
	raw, _ := json.Marshal([]doctorRequest{a, b})
	cmd := exec.Command(python, "-B", "-c", doctorRemoteSource)
	cmd.Stdin = bytes.NewReader(raw)
	out, e := cmd.Output()
	if e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("unexpected output %s", out)
	}
	for i, expected := range []doctorRequest{a, b} {
		var v doctorWire
		if strictJSON(strings.NewReader(lines[i]), &v) != nil || !validDoctorWire(v, expected) {
			t.Fatalf("invalid wire %s", lines[i])
		}
		if i == 0 && v.Status != "up" {
			t.Fatal("localhost DNS failed")
		}
		if i == 1 && (v.Status != "unsupported" || v.ErrorCode != "ADDRESS_BLOCKED") {
			t.Fatal("blocked address contacted")
		}
	}
}

package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
)

// Run the actual packaged readiness functions with a simulated monotonic clock.
// No /opt writes, real process signals, sleeps, firewall or router operations.
func TestW45ACPackagedReadiness(t *testing.T) {
	source, err := os.ReadFile("../../../dns-router-runtime/packaging/S95routerforge-dns-router-dev")
	if err != nil {
		t.Fatal(err)
	}
	s := string(source)
	start := strings.Index(s, "probe_readiness() {\n")
	end := strings.Index(s, "start_service() {\n")
	if start < 0 || end <= start {
		t.Fatal("packaged readiness functions missing")
	}
	functions := s[start:end]
	for _, tc := range []struct {
		name string
		want string
		ok   bool
	}{
		{"immediate", "READY:123 elapsed_s=0", true},
		{"late", "READY:123 elapsed_s=75", true},
		{"boundary", "READY:123 elapsed_s=120", true},
		{"timeout", "STARTUP_READINESS_TIMEOUT elapsed_s=120 state=STARTING", false},
		{"pending", "STARTUP_READINESS_TIMEOUT elapsed_s=120 state=PROBE_PENDING", false},
		{"degraded", "STARTUP_DEGRADED", false},
		{"dead", "EARLY_EXIT", false},
		{"ownership", "STARTUP_OWNERSHIP_CHANGED", false},
		{"pid_reuse", "STARTUP_OWNERSHIP_CHANGED", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			socket := filepath.Join(dir, "s")
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			const fixture = `
clock=0
p=123
started=100
BIN=fake_probe
SOCK=$2
MARKER=$3
MODE=$1
monotonic_seconds() { echo "$clock"; }
sleep() { clock=$((clock+$1)); }
fail() { echo "RF_DNS_ROUTER_DEV: FAIL: $*" >&2; return 1; }
kill() { [ "$MODE" != dead ] || [ "$clock" -lt 3 ]; }
owned() {
  if [ "$MODE" = ownership ] && [ -f "$MARKER" ]; then return 1; fi
  p=123
  if [ "$MODE" = pid_reuse ] && [ -f "$MARKER" ]; then started=101; else started=100; fi
  return 0
}
fake_probe() {
  case "$MODE" in
    immediate) echo READY ;;
    late) if [ "$clock" -ge 75 ]; then echo READY; else echo STARTING; fi ;;
    boundary)
      if [ "$clock" -ge 120 ]; then
        if [ -f "$MARKER" ]; then echo READY; else : > "$MARKER"; echo STARTING; fi
      else echo STARTING; fi ;;
    timeout|dead) echo STARTING ;;
    pending) return 1 ;;
    degraded) echo DEGRADED ;;
    ownership|pid_reuse) : > "$MARKER"; echo READY ;;
    *) return 1 ;;
  esac
}
`
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd, err := safety.CommandContext(ctx, "sh", "-c", fixture+functions+"\nwait_ready\n", "fixture", tc.name, socket, filepath.Join(dir, "marker"))
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil || (err == nil) != tc.ok || !strings.Contains(string(out), tc.want) {
				t.Fatalf("result=%v, output=%s", err, out)
			}
			if !tc.ok && strings.Contains(string(out), "READY:123 elapsed_s=") {
				t.Fatalf("false readiness: %s", out)
			}
		})
	}
}

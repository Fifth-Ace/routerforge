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
		mode string
	}{
		{"immediate", "READY:123 elapsed_s=0", true, "strict"},
		{"late", "READY:123 elapsed_s=75", true, "strict"},
		{"boundary", "READY:123 elapsed_s=120", true, "strict"},
		{"timeout", "STARTUP_READINESS_TIMEOUT elapsed_s=120 state=STARTING", false, "strict"},
		{"pending", "STARTUP_READINESS_TIMEOUT elapsed_s=120 state=PROBE_PENDING", false, "strict"},
		{"degraded", "STARTUP_DEGRADED", false, "strict"},
		{"dead", "EARLY_EXIT", false, "strict"},
		{"ownership", "STARTUP_OWNERSHIP_CHANGED", false, "strict"},
		{"pid_reuse", "STARTUP_OWNERSHIP_CHANGED", false, "strict"},
		{"immediate", "READY:123 elapsed_s=0", true, "package"},
		{"degraded", "PACKAGE_MANAGEMENT_READY:123 service=DEGRADED", true, "package"},
		{"degraded_api_failed", "PACKAGE_MANAGEMENT_UNAVAILABLE", false, "package"},
		{"degraded_ownership", "STARTUP_OWNERSHIP_CHANGED", false, "package"},
		{"degraded_pid_reuse", "STARTUP_OWNERSHIP_CHANGED", false, "package"},
		{"timeout", "STARTUP_READINESS_TIMEOUT elapsed_s=120 state=STARTING", false, "package"},
		{"pending", "STARTUP_READINESS_TIMEOUT elapsed_s=120 state=PROBE_PENDING", false, "package"},
		{"dead", "EARLY_EXIT", false, "package"},
	} {
		t.Run(tc.mode+"/"+tc.name, func(t *testing.T) {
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
READINESS_MODE=$4
monotonic_seconds() { echo "$clock"; }
sleep() { clock=$((clock+$1)); }
fail() { echo "RF_DNS_ROUTER_DEV: FAIL: $*" >&2; return 1; }
kill() { [ "$MODE" != dead ] || [ "$clock" -lt 3 ]; }
owned() {
  case "$MODE" in ownership|degraded_ownership) if [ -f "$MARKER" ]; then return 1; fi ;; esac
  p=123
  case "$MODE" in pid_reuse|degraded_pid_reuse) if [ -f "$MARKER" ]; then started=101; else started=100; fi ;; *) started=100 ;; esac
  return 0
}
fake_probe() {
  if [ "$3" = --service-status ]; then
    case "$MODE" in
      degraded_api_failed) return 1 ;;
      degraded_ownership|degraded_pid_reuse) : > "$MARKER" ;;
    esac
    return 0
  fi
  case "$MODE" in
    immediate) echo READY ;;
    late) if [ "$clock" -ge 75 ]; then echo READY; else echo STARTING; fi ;;
    boundary)
      if [ "$clock" -ge 120 ]; then
        if [ -f "$MARKER" ]; then echo READY; else : > "$MARKER"; echo STARTING; fi
      else echo STARTING; fi ;;
    timeout|dead) echo STARTING ;;
    pending) return 1 ;;
    degraded|degraded_api_failed|degraded_ownership|degraded_pid_reuse) echo DEGRADED ;;
    ownership|pid_reuse) : > "$MARKER"; echo READY ;;
    *) return 1 ;;
  esac
}
`
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd, err := safety.CommandContext(ctx, "sh", "-c", fixture+functions+"\nwait_ready \"$READINESS_MODE\"\n", "fixture", tc.name, socket, filepath.Join(dir, "marker"), tc.mode)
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

// Exercise the actual postinst after rebasing its fixed /opt paths into a
// disposable directory. Never run OPKG or a real service in this fixture.
func TestP0DNSPostinstConfiguresManagement(t *testing.T) {
	source, err := os.ReadFile("../../../dns-router-runtime/packaging/postinst-dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                    string
		existing, link, badInit bool
	}{
		{"existing", true, false, false},
		{"fresh", false, false, false},
		{"symlink", false, true, false},
		{"management-failure", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := filepath.Join(root, "etc/routerforge/dns-router/config.json")
			init := filepath.Join(root, "etc/init.d/S95routerforge-dns-router")
			example := filepath.Join(root, "share/routerforge/dns-router/example.json")
			called := filepath.Join(root, "called")
			for _, p := range []string{cfg, init, example} {
				if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(example, []byte("example"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.existing {
				if err := os.WriteFile(cfg, []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.link {
				if err := os.Symlink(example, cfg); err != nil {
					t.Fatal(err)
				}
			}
			fixture := "#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = configure ] || exit 8\nprintf '%s' \"$1\" > \"$RF_POSTINST_FIXTURE\"\n"
			if tc.badInit {
				fixture += "exit 9\n"
			}
			if err := os.WriteFile(init, []byte(fixture), 0700); err != nil {
				t.Fatal(err)
			}
			// Quote the fixed paths after rebasing into the temporary fixture.
			script := strings.NewReplacer(
				"/opt/etc/routerforge/dns-router/config.json", "\"$RF_POSTINST_ROOT/etc/routerforge/dns-router/config.json\"",
				"/opt/etc/routerforge/dns-router", "\"$RF_POSTINST_ROOT/etc/routerforge/dns-router\"",
				"/opt/share/routerforge/dns-router/example.json", "\"$RF_POSTINST_ROOT/share/routerforge/dns-router/example.json\"",
				"/opt/etc/init.d/S95routerforge-dns-router", "\"$RF_POSTINST_ROOT/etc/init.d/S95routerforge-dns-router\"",
			).Replace(string(source))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd, err := safety.CommandContext(ctx, "sh", "-c", script)
			if err != nil {
				t.Fatal(err)
			}
			cmd.Env = append(os.Environ(), "RF_POSTINST_FIXTURE="+called, "RF_POSTINST_ROOT="+root)
			out, err := cmd.CombinedOutput()
			if (err != nil) != (tc.link || tc.badInit) {
				t.Fatalf("result=%v output=%s", err, out)
			}
			if tc.link {
				if _, e := os.Stat(called); !os.IsNotExist(e) {
					t.Fatal("symlink triggered lifecycle")
				}
				return
			}
			if raw, err := os.ReadFile(called); err != nil || string(raw) != "configure" {
				t.Fatal("wrong lifecycle mode", err)
			}
			want := "example"
			if tc.existing {
				want = "existing"
			}
			if raw, err := os.ReadFile(cfg); err != nil || string(raw) != want {
				t.Fatal("configuration changed", err)
			}
		})
	}
}

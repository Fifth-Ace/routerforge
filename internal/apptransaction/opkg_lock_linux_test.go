//go:build linux

package apptransaction

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOPKGLockExactWorkerLog(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		code         int
		want         bool
	}{
		{"refused", "Collected errors:\n " + opkgLockDiagnostic + "\n", 255, true},
		{"duplicate", strings.Repeat("Collected errors:\n "+opkgLockDiagnostic+"\n", 2), 255, true},
		{"unpacked", "Upgrading routerforge-core\nCollected errors:\n " + opkgLockDiagnostic + "\n", 255, false},
		{"script", "Collected errors:\n " + opkgLockDiagnostic + "\n * postinst failed\n", 255, false},
		{"other-lock", "Collected errors:\n " + strings.Replace(opkgLockDiagnostic, "/opt/tmp/", "/tmp/", 1) + "\n", 255, false},
		{"other-exit", "Collected errors:\n " + opkgLockDiagnostic + "\n", 1, false},
		{"truncated", opkgLockDiagnostic + "\n", 255, false},
		{"oversize", strings.Repeat(" ", 4097) + "Collected errors:\n " + opkgLockDiagnostic + "\n", 255, false},
		{"success", "Configuring routerforge-core.\n", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, err := os.OpenFile(filepath.Join(t.TempDir(), "worker.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			// Previous package output is outside the current invocation window.
			if _, err = log.WriteString("INSTALL_DONE routerforge-profiling elapsed_ms=738 error=<nil>\n"); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", "-c", "printf '%s' \"$1\" >&2; exit \"$2\"", "opkg-test", tc.output, fmt.Sprint(tc.code))
			busy, err := runOPKGInstallCommand(cmd, log, log)
			if busy != tc.want || (err == nil) != (tc.code == 0) {
				t.Fatalf("busy=%v error=%v", busy, err)
			}
		})
	}
}

func TestOPKGLockRetryBoundaries(t *testing.T) {
	refused := errors.New("lock refused")
	for _, tc := range []struct {
		name                     string
		states                   []bool
		recheckErr               error
		cancel                   bool
		wantAttempts, wantChecks int
		wantSuccess              bool
	}{
		{"core-released", []bool{true, false}, nil, false, 2, 1, true},
		{"real-failure", []bool{false}, nil, false, 1, 0, false},
		{"busy-then-real-failure", []bool{true, false, false}, nil, false, 2, 1, false},
		{"version-drift", []bool{true, false}, errors.New("version changed"), false, 1, 1, false},
		{"asset-drift", []bool{true, false}, errors.New("asset changed"), false, 1, 1, false},
		{"persistent-lock", []bool{true, true, true, true}, nil, false, 3, 2, false},
		{"cancelled", []bool{true, false}, nil, true, 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempts, checks := 0, 0
			err := retryOPKGLock(ctx, "routerforge-core", time.Second, time.Millisecond, 2, func() (bool, error) {
				i := attempts
				attempts++
				if tc.cancel {
					cancel()
				}
				if tc.states[i] {
					return true, refused
				}
				if tc.wantSuccess {
					return false, nil
				}
				return false, errors.New("real install failure")
			}, func(context.Context) error { checks++; return tc.recheckErr })
			if (err == nil) != tc.wantSuccess || attempts != tc.wantAttempts || checks != tc.wantChecks {
				t.Fatalf("err=%v attempts=%d checks=%d", err, attempts, checks)
			}
		})
	}
}

func TestOPKGLockRetryDeadline(t *testing.T) {
	calls := 0
	err := retryOPKGLock(context.Background(), "routerforge-core", time.Millisecond, time.Second, 6, func() (bool, error) { calls++; return true, errors.New("busy") }, func(context.Context) error { t.Fatal("readback after deadline"); return nil })
	if err == nil || calls != 1 {
		t.Fatalf("%v calls=%d", err, calls)
	}
}

// Exercise a real command refusal followed by a successful Core installation
// with the same direct log file and the retry admission callback.
func TestOPKGLockReleasedBeforeCoreInstall(t *testing.T) {
	dir := t.TempDir()
	log, err := os.OpenFile(filepath.Join(dir, "worker.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	marker := filepath.Join(dir, "attempted")
	script := `if [ ! -e "$1" ]; then : > "$1"; printf 'Collected errors:\n %s\n' "$2" >&2; exit 255; fi; printf 'Configuring routerforge-core.\n'`
	attempts, checks := 0, 0
	err = retryOPKGLock(context.Background(), "routerforge-core", time.Second, time.Millisecond, 6, func() (bool, error) {
		attempts++
		return runOPKGInstallCommand(exec.Command("/bin/sh", "-c", script, "opkg-test", marker, opkgLockDiagnostic), log, log)
	}, func(context.Context) error { checks++; return nil })
	if err != nil || attempts != 2 || checks != 1 {
		t.Fatalf("%v attempts=%d checks=%d", err, attempts, checks)
	}
}

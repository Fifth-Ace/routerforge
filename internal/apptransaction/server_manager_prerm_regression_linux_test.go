//go:build linux

package apptransaction

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerManagerPrermStopIdempotence(t *testing.T) {
	raw, err := os.ReadFile("../../modules/server-manager/packaging/prerm")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, stop, pids, probe string
		socket, pass            bool
	}{
		{"already-stopped", "1", "", "1", false, true},
		{"normal-stop", "0", "", "1", false, true},
		{"late-stop", "255", "", "1", false, true},
		{"live-after-error", "255", "123", "0", true, false},
		{"live-after-success", "0", "123", "0", true, false},
		{"stale-socket", "1", "", "1", true, true},
		{"probe-error", "0", "", "2", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			init := filepath.Join(dir, "init")
			sock := filepath.Join(dir, "socket")
			pidfile := filepath.Join(dir, "pidfile")
			write := func(path, data string, mode os.FileMode) {
				t.Helper()
				if e := os.WriteFile(path, []byte(data), mode); e != nil {
					t.Fatal(e)
				}
			}
			write(init, "#!/bin/sh\nexit "+tc.stop+"\n", 0700)
			write(filepath.Join(dir, "pidof"), "#!/bin/sh\nprintf '%s' '"+tc.pids+"'\nexit "+tc.probe+"\n", 0700)
			if tc.socket {
				write(sock, "stale", 0600)
			}
			script := strings.NewReplacer("/opt/etc/init.d/S99routerforge-server-manager", init, "/opt/var/run/routerforge-server-manager.sock", sock, "/opt/var/run/routerforge-server-manager.pid", pidfile).Replace(string(raw))
			if tc.name == "stale-socket" {
				write(pidfile, "9999\n", 0600)
			}
			cmd := exec.Command("/bin/sh", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
			out, e := cmd.CombinedOutput()
			if (e == nil) != tc.pass {
				t.Fatalf("pass=%t error=%v output=%s", tc.pass, e, out)
			}
			if tc.name == "stale-socket" {
				if _, statErr := os.Lstat(sock); !os.IsNotExist(statErr) {
					t.Fatalf("stale socket not cleaned: %v", statErr)
				}
				if _, statErr := os.Lstat(pidfile); !os.IsNotExist(statErr) {
					t.Fatalf("stale pid file not cleaned: %v", statErr)
				}
			}
			if strings.Contains(tc.name, "live-after") {
				if _, statErr := os.Lstat(sock); !os.IsNotExist(statErr) {
					t.Fatalf("live socket unexpectedly changed: %v", statErr)
				}
			}
		})
	}
}

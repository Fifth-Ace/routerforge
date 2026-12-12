package universalbackup

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurrentBootGuardForwardsActionAndCaller(t *testing.T) {
	dir := t.TempDir()
	body := strings.ReplaceAll(currentGuardBody, "/opt/.rf-current-restore/worker", filepath.Join(dir, "worker"))
	// This executable records arguments only. It never uses the live /opt.
	if err := os.WriteFile(filepath.Join(dir, "worker"), []byte("#!/bin/sh\nprintf '%s\n' \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	guard := filepath.Join(dir, "guard")
	if err := os.WriteFile(guard, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "stop"} {
		out, err := exec.Command("/bin/sh", guard, action, "firmware caller").CombinedOutput()
		if err != nil || string(out) != "--current-restore-boot\n"+action+"\nfirmware caller\n" {
			t.Fatalf("guard: %q %v", out, err)
		}
	}
}

func TestCurrentServiceHealthUnixHTTP(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "health.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" {
			http.Error(w, "missing", 404)
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	})}
	go server.Serve(listener)
	defer server.Close()
	if err := currentHTTPHealth(context.Background(), "http://localhost/v1/health", socket); err != nil {
		t.Fatal(err)
	}
	if err := currentHTTPHealth(context.Background(), "http://localhost/missing", socket); err == nil {
		t.Fatal("unhealthy response accepted")
	}
}

func TestCurrentRestoreWorkspaceExcludedFromSelectiveCapture(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, currentSwapWork)
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(work, currentKeyFile)
	if err := os.WriteFile(key, []byte("fixture credential"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Normalize(root, []string{key}, filepath.Join(root, "backups")); err == nil {
		t.Fatal("transaction key accepted as direct source")
	}
	if err := os.WriteFile(filepath.Join(root, "regular"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	got, err := Capture(context.Background(), &archive, root, filepath.Join(root, "backups"), []string{root}, nil)
	if err != nil || got.Excluded != 1 {
		t.Fatalf("workspace exclusion: excluded=%d err=%v", got.Excluded, err)
	}
}

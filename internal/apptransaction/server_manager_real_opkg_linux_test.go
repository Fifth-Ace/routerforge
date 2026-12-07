//go:build linux && rf_opkg_acceptance

package apptransaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Actual production IPKs, actual OPKG and native build of the same Server
// runtime. Only rc.func is a fixture; ARM64 cannot execute on the x64 lab.
func TestRealServerManagerOPKGAcceptance(t *testing.T) {
	labGuard(t)
	mode := os.Getenv("RF_LAB_CASE")
	if mode != "server-off" && mode != "server-on" && mode != "server-disabled" && mode != "server-legacy-off" && mode != "server-legacy-on" {
		t.Fatal("invalid server acceptance mode")
	}
	dirs, err := os.ReadDir("/opt")
	labMust(t, err)
	if len(dirs) != 0 {
		t.Fatal("nonempty /opt")
	}
	for _, d := range []string{"/opt/bin", "/opt/etc/init.d", "/opt/etc/routerforge/modules-disabled", "/opt/var/lock", "/opt/var/run", "/opt/lib/opkg/info", "/opt/var/opkg-lists", "/opt/tmp", labRoot} {
		labMust(t, os.MkdirAll(d, 0700))
	}
	labWrite(t, "/opt/bin/opkg", labRead(t, "/lab/opkg"), 0700)
	labWrite(t, "/opt/etc/opkg.conf", []byte("dest root /\nlists_dir ext /opt/var/opkg-lists\narch all 1\narch aarch64-3.10 100\n"), 0600)
	labWrite(t, "/opt/etc/routerforge/module-abi-v1", []byte("1\n"), 0644)
	const marker = "/opt/etc/routerforge/server-manager.enabled"
	const disabled = "/opt/etc/routerforge/modules-disabled/server-manager"
	const catalog = "/opt/etc/routerforge/policy-catalog-v1.json"
	const serviceLog = labRoot + "/server-service.log"
	labWrite(t, catalog, []byte("fixture catalogue: must not change\n"), 0600)
	// The native test executable is /lab/server-native, not the ARM64 package
	// basename. Emulate the device pidof result only for that fixture name.
	labWrite(t, "/opt/bin/pidof", []byte(`#!/bin/sh
[ "$#" = 1 ] && [ "$1" = routerforge-server-manager ] || exit 2
file=/opt/var/rf-acceptance/server.pid
[ -f "$file" ] || exit 1
p=$(cat "$file") || exit 2
case "$p" in ''|*[!0-9]*) exit 2;; esac
[ "$(readlink /proc/$p/exe 2>/dev/null)" = /lab/server-native ] || exit 1
printf '%s\n' "$p"
`), 0700)
	labWrite(t, "/opt/etc/init.d/rc.func", []byte(`set -eu
root=/opt/var/rf-acceptance
sock=/opt/var/run/routerforge-server-manager.sock
case "$1" in
start)
 test "$ENABLED" = yes || exit 9
 test ! -e "$sock"
 /lab/server-native </dev/null >"$root/server.log" 2>&1 &
 echo "$!" > "$root/server.pid"
 printf 'start\n' >> "$root/server-service.log"
 ;;
stop)
 if [ -f "$root/server.pid" ]; then
   kill "$(cat "$root/server.pid")" 2>/dev/null || true
   n=0
   while [ -S "$sock" ]; do
       n=$((n+1)); [ "$n" -le 5 ] || exit 7; sleep 1
   done
   rm -f "$root/server.pid"
 fi
 printf 'stop\n' >> "$root/server-service.log"
 ;;
*) exit 8 ;;
esac
`), 0700)
	labOPKG(t, "install", "/lab/core-fixture.ipk")
	legacy := strings.HasPrefix(mode, "server-legacy-")
	if legacy {
		labOPKG(t, "install", "/lab/server-legacy.ipk")
	} else {
		labOPKG(t, "install", "/lab/server-1.ipk")
	}
	sha := os.Getenv("RF_LAB_COMMIT")
	if len(sha) != 40 {
		t.Fatal("invalid commit")
	}
	if legacy {
		if labVersion(t, "routerforge-server-manager") != "1~dev.r1.c85d2118e093" || labExists(marker) || labExists(serviceLog) {
			t.Fatal("legacy baseline drift")
		}
		if mode == "server-legacy-on" {
			labWrite(t, marker, nil, 0644)
		}
	} else {
		if labVersion(t, "routerforge-server-manager") != "1~dev.r1."+sha[:12] || !labExists(marker) || !labExists(serviceLog) {
			t.Fatal("fresh install did not activate service")
		}
		verifyServerHealth(t)
		if mode == "server-off" {
			labMust(t, os.Remove(marker))
		}
	}
	if mode == "server-disabled" {
		labWrite(t, disabled, nil, 0644)
	}
	// Execute the actual Server IPK through the production simple Worker hooks,
	// including the shared mutation lease, exact staged SHA and installed-version
	// verification. No network or host /opt is used by this isolated fixture.
	data := labRead(t, "/lab/server-2.ipk")
	hash := sha256.Sum256(data)
	v := "1~dev.r2." + sha[:12]
	pkg := Package{Name: "routerforge-server-manager", Version: v, SHA256: hex.EncodeToString(hash[:]), Asset: "routerforge-server-manager_" + strings.ReplaceAll(v, "~", "-") + "_aarch64-3.10.ipk", Size: int64(len(data))}
	plan := Plan{ID: "server-worker-acceptance", Channel: "dev", Target: "aarch64-3.10", Commit: sha, Packages: []Package{pkg}}
	lockDir := filepath.Join(labRoot, "server-coordinator")
	dir := filepath.Join(lockDir, "active")
	labMust(t, os.MkdirAll(dir, 0700))
	lease, err := AcquireMutationLease(lockDir)
	labMust(t, err)
	stage, err := NewStaging(dir, plan)
	labMust(t, err)
	labWrite(t, filepath.Join(dir, pkg.Asset), data, 0600)
	adapter, err := NewVerifiedOPKG(stage, lockDir, lease, func(context.Context, Package) error { return nil })
	labMust(t, err)
	journal, err := stage.store.Execute(context.Background(), plan, &simpleUpdateHooks{VerifiedOPKG: adapter, dir: dir, plan: plan})
	labMust(t, err)
	if journal.Phase != Completed || journal.Next != 1 {
		t.Fatal("worker did not complete Server Module update", journal)
	}
	labMust(t, lease.Close())
	lease, err = AcquireMutationLease(lockDir)
	labMust(t, err)
	labMust(t, lease.Close())
	t.Log("SERVER_MANAGER_SIMPLE_WORKER: PASS / exact staged IPK / OPKG / lease audit / version verified")
	if labVersion(t, "routerforge-server-manager") != "1~dev.r2."+sha[:12] || labExists(marker) != (mode != "server-off" && mode != "server-legacy-off") || labExists(disabled) != (mode == "server-disabled") {
		t.Fatal("upgrade lost activation intent")
	}
	if mode == "server-on" || mode == "server-legacy-on" {
		verifyServerHealth(t)
	} else if labExists("/opt/var/run/routerforge-server-manager.sock") {
		t.Fatal("disabled or boot-off service started")
	}
	got := string(labRead(t, serviceLog))
	if strings.Count(got, "start\n") != map[string]int{"server-on": 2, "server-off": 1, "server-disabled": 1, "server-legacy-off": 0, "server-legacy-on": 1}[mode] || !strings.Contains(got, "stop\n") {
		t.Fatal("unexpected upgrade service operations", got)
	}
	if mode == "server-off" || mode == "server-legacy-off" {
		const svc = "/opt/etc/init.d/S99routerforge-server-manager"
		for _, action := range []string{"manual-start", "stop"} {
			b, e := exec.Command(svc, action).CombinedOutput()
			t.Logf("%s: %s", action, b)
			labMust(t, e)
			if action == "manual-start" {
				labWait(t, "manual start", func() bool { return labExists("/opt/var/run/routerforge-server-manager.sock") })
				verifyServerHealth(t)
			}
			if labExists(marker) {
				t.Fatal("manual lifecycle changed boot preference")
			}
		}
		if labExists("/opt/var/run/routerforge-server-manager.sock") {
			t.Fatal("manual stop failed")
		}
	}
	labOPKG(t, "remove", "routerforge-server-manager")
	if strings.Contains(labOPKG(t, "list-installed"), "routerforge-server-manager - ") || labExists("/opt/bin/routerforge-server-manager") {
		t.Fatal("package not removed")
	}
	if string(labRead(t, catalog)) != "fixture catalogue: must not change\n" {
		t.Fatal("shared catalog changed")
	}
	t.Log("SERVER_MANAGER_REAL_OPKG: PASS / " + mode + " / ACTUAL IPK / NATIVE SOCKET HEALTH")
}

func verifyServerHealth(t *testing.T) {
	t.Helper()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", "/opt/var/run/routerforge-server-manager.sock")
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	r, e := client.Get("http://unix/v1/health")
	labMust(t, e)
	defer r.Body.Close()
	var h struct {
		ID             string `json:"id"`
		Monitoring     bool   `json:"monitoring"`
		PollingEnabled bool   `json:"polling_enabled"`
		APIVersion     int    `json:"api_version"`
	}
	labMust(t, json.NewDecoder(r.Body).Decode(&h))
	if r.StatusCode != 200 || h.ID != "server-manager" || !h.Monitoring || h.PollingEnabled || h.APIVersion != 1 {
		t.Fatal("invalid native health", r.StatusCode, h)
	}
}

//go:build linux && rf_opkg_acceptance

package apptransaction

import (
	"os"
	"strings"
	"testing"
)

// Actual production IPKs, actual OPKG, existing disposable /opt. The service
// helper is synthetic because the ARM64 binary cannot run on the x64 lab.
func TestRealServerManagerOPKGAcceptance(t *testing.T) {
	labGuard(t)
	mode := os.Getenv("RF_LAB_CASE")
	if mode != "server-off" && mode != "server-on" && mode != "server-disabled" {
		t.Fatal("invalid server acceptance mode")
	}
	dirs, err := os.ReadDir("/opt")
	labMust(t, err)
	if len(dirs) != 0 {
		t.Fatal("nonempty /opt")
	}
	for _, d := range []string{"/opt/bin", "/opt/etc/init.d", "/opt/etc/routerforge/modules-disabled", "/opt/var/lock", "/opt/lib/opkg/info", "/opt/var/opkg-lists", "/opt/tmp", labRoot} {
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
	labWrite(t, "/opt/etc/init.d/rc.func", []byte(`case "$1" in
start) test "$ENABLED" = yes || exit 9; printf 'start\n' >> /opt/var/rf-acceptance/server-service.log ;;
stop) printf 'stop\n' >> /opt/var/rf-acceptance/server-service.log ;;
*) exit 8 ;;
esac
`), 0700)
	labOPKG(t, "install", "/lab/core-fixture.ipk")
	labOPKG(t, "install", "/lab/server-1.ipk")
	sha := os.Getenv("RF_LAB_COMMIT")
	if len(sha) != 40 {
		t.Fatal("invalid commit")
	}
	if labVersion(t, "routerforge-server-manager") != "1~dev.r1."+sha[:12] || labExists(marker) || labExists(serviceLog) {
		t.Fatal("fresh install activated service")
	}
	if mode != "server-off" {
		labWrite(t, marker, nil, 0644)
	}
	if mode == "server-disabled" {
		labWrite(t, disabled, nil, 0644)
	}
	labOPKG(t, "install", "/lab/server-2.ipk")
	if labVersion(t, "routerforge-server-manager") != "1~dev.r2."+sha[:12] || labExists(marker) != (mode != "server-off") || labExists(disabled) != (mode == "server-disabled") {
		t.Fatal("upgrade lost activation intent")
	}
	got := string(labRead(t, serviceLog))
	if strings.Count(got, "start\n") != map[bool]int{true: 1, false: 0}[mode == "server-on"] || !strings.Contains(got, "stop\n") {
		t.Fatal("unexpected upgrade service operations", got)
	}
	labOPKG(t, "remove", "routerforge-server-manager")
	if strings.Contains(labOPKG(t, "list-installed"), "routerforge-server-manager - ") || labExists("/opt/bin/routerforge-server-manager") {
		t.Fatal("package not removed")
	}
	if string(labRead(t, catalog)) != "fixture catalogue: must not change\n" {
		t.Fatal("shared catalog changed")
	}
	t.Log("SERVER_MANAGER_REAL_OPKG: PASS / " + mode + " / ACTUAL IPK / FIXTURE SERVICE")
}

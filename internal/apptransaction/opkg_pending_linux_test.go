//go:build linux

package apptransaction

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPendingOPKGPackages(t *testing.T) {
	record := func(name, state string) string {
		return "Package: " + name + "\nVersion: 1\nStatus: install user " + state + "\n\n"
	}
	clean := record("routerforge-dns-router", "installed") + record("routerforge-dns", "not-installed") + record("old", "config-files") + record("libstdc++", "installed")
	for _, tc := range []struct {
		name, raw string
		want      []string
		bad       bool
	}{
		{"clean", clean, []string{}, false},
		{"incident", clean + record("routerforge-dns-router", "unpacked"), []string{"routerforge-dns-router:unpacked"}, false},
		{"third-party", clean + record("other", "half-configured") + record("aaa", "half-installed") + record("other", "half-configured"), []string{"aaa:half-installed", "other:half-configured"}, false},
		{"failed", record("a", "post-inst-failed") + record("b", "removal-failed"), []string{"a:post-inst-failed", "b:removal-failed"}, false},
		{"crlf", strings.ReplaceAll(clean, "\n", "\r\n"), []string{}, false},
		{"empty", "", nil, true},
		{"missing-status", "Package: aaa\nVersion: 1\n", nil, true},
		{"unknown-status", record("a", "bad"), nil, true},
		{"duplicate", "Package: a\nStatus: install user installed\nStatus: install user unpacked\n", nil, true},
		{"unsafe-name", record("a/../b", "unpacked"), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pendingOPKGPackages(tc.raw)
			if (err != nil) != tc.bad || !reflect.DeepEqual(got, tc.want) {
				t.Fatal(got, err)
			}
		})
	}
}

func TestPendingOPKGWorkerStopsBeforeDownload(t *testing.T) {
	ctx := context.Background()
	st, p := stagedFixture(t, []byte("fixture"))
	lock := store(t)
	lease, err := AcquireMutationLease(lock.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	// No executable or download can be reached by the rejected preflight.
	a, err := newVerifiedOPKG(st, lock.dir, lease, "/nonexistent/opkg", func(context.Context, Package) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "status")
	h := &simpleUpdateHooks{VerifiedOPKG: a, packageDatabase: path}
	original := "Package: routerforge-dns-router\nVersion: 1\nStatus: install user unpacked\n\nPackage: routerforge-network-tools\nVersion: 1\nStatus: install user installed\n\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := h.PrepareBatch(ctx, []Package{p}); n != 0 || !errors.Is(err, ErrPackagePrecheck) || !strings.Contains(err.Error(), "routerforge-dns-router:unpacked") {
		t.Fatal(n, err)
	}
	if err := h.Check(ctx, p); err == nil || !strings.Contains(err.Error(), "routerforge-dns-router:unpacked") {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != original {
		t.Fatal("database modified", err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(original, "unpacked", "installed", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.Check(ctx, p); err != nil {
		t.Fatal(err)
	}
	link := path + "-link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	h.packageDatabase = link
	if err := h.Check(ctx, p); err == nil {
		t.Fatal("accepted symlink database")
	}
}

func TestPendingOPKGJournalUsesPrecheckCode(t *testing.T) {
	ctx := context.Background()
	st, p := stagedFixture(t, []byte("fixture"))
	lock := store(t)
	lease, err := AcquireMutationLease(lock.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	a, err := newVerifiedOPKG(st, lock.dir, lease, "/nonexistent/opkg", func(context.Context, Package) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "status")
	if err := os.WriteFile(path, []byte("Package: routerforge-dns-router\nStatus: install user unpacked\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := fixture()
	plan.Packages = []Package{p}
	h := &simpleUpdateHooks{VerifiedOPKG: a, plan: plan, packageDatabase: path}
	j, err := st.store.Execute(ctx, plan, h)
	if !errors.Is(err, ErrPackagePrecheck) || j.Phase != Failed || j.ErrorCode != "package_precheck_failed" || j.Downloaded != 0 || j.Next != 0 {
		t.Fatal(j, err)
	}
}

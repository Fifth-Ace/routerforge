package universalbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/apptransaction"
	"golang.org/x/sys/unix"
)

func currentStatusFixture(name, version, arch, status string) string {
	return "Package: " + name + "\nVersion: " + version + "\nArchitecture: " + arch + "\nStatus: " + status + "\n\n"
}

func TestCurrentOPKGVerifiesFinalVersionsAndOtherPackages(t *testing.T) {
	plan := apptransaction.Plan{Target: "aarch64-3.10", Packages: []apptransaction.Package{{Name: "routerforge-core", Version: "v2"}, {Name: "routerforge-admin", Version: "v2"}}}
	installed := "install user installed"
	core := currentStatusFixture("routerforge-core", "v2", plan.Target, installed)
	admin := currentStatusFixture("routerforge-admin", "v2", plan.Target, installed)
	other := currentStatusFixture("other", "v2", plan.Target, installed)
	history := currentStatusFixture("other", "v1", plan.Target, "install prefer,user not-installed")
	parse := func(raw string) *currentPackageInventory {
		t.Helper()
		rows, err := currentParseOPKGStatus([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := parse(other + history)
	for _, tc := range []struct {
		name, raw string
		wantErr   bool
	}{
		{"valid-reordered", history + admin + other + core, false},
		{"flag-order-only", core + admin + other + strings.Replace(history, "prefer,user", "user,prefer", 1), false},
		{"missing-admin", core + other + history, true},
		{"admin-history-only", core + other + history + strings.Replace(admin, "user installed", "prefer not-installed", 1), true},
		{"wrong-core-version", strings.Replace(core, "Version: v2", "Version: v1", 1) + admin + other + history, true},
		{"wrong-core-architecture", strings.Replace(core, plan.Target, "all", 1) + admin + other + history, true},
		{"dependency-removal", core + admin + history, true},
		{"dependency-addition", core + admin + other + history + currentStatusFixture("added", "v1", "all", installed), true},
		{"dependency-version-change", core + admin + strings.Replace(other, "Version: v2", "Version: v3", 1) + history, true},
		{"history-removal", core + admin + other, true},
		{"history-status-change", core + admin + other + strings.Replace(history, "prefer,user", "user", 1), true},
		{"history-addition", core + admin + other + history + currentStatusFixture("other", "v0", plan.Target, "install prefer not-installed"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := currentCheckControlVersions(before, parse(tc.raw), plan); (err != nil) != tc.wantErr {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}

func TestCurrentOPKGHistoricalVersions(t *testing.T) {
	const arch = "aarch64-3.10"
	active := currentStatusFixture("routerforge-dns", "1~dev.r1610.4ddc8476df33", arch, "install user installed")
	h1 := currentStatusFixture("routerforge-dns", "0.4.20", arch, "install prefer not-installed")
	h2 := currentStatusFixture("routerforge-dns", "0.4.17-beta", arch, "install prefer not-installed")
	p := currentStatusFixture("routerforge-profiling", "1~dev.r1610.4ddc8476df33", arch, "install user installed")
	ph := currentStatusFixture("routerforge-profiling", "0.7.1~dev.r322.6f2ea418f1c0", arch, "install prefer,user not-installed")
	for _, raw := range []string{active + h1 + h2 + p + ph, ph + h2 + h1 + p + active} {
		rows, err := currentParseOPKGStatus([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if len(rows.records) != 5 || len(rows.active) != 2 || rows.active["routerforge-dns"].Version != "1~dev.r1610.4ddc8476df33" || !currentPackageInstalled(rows.active["routerforge-profiling"]) {
			t.Fatal("historical records shadowed installed packages or were lost")
		}
	}
	rows, err := currentParseOPKGStatus([]byte(h1 + h2))
	if err != nil || len(rows.active) != 0 || len(rows.records) != 2 {
		t.Fatalf("history only: %v", err)
	}
	for _, tc := range []struct{ name, raw, want string }{
		{"identical-history", active + h1 + h1, "duplicate package identity"},
		{"same-version-conflicting-state", active + strings.Replace(active, "user installed", "prefer not-installed", 1), "duplicate package identity"},
		{"two-installed-versions", active + strings.Replace(h1, "prefer not-installed", "user installed", 1), "multiple non-historical"},
		{"two-installed-architectures", active + strings.Replace(active, arch, "all", 1), "multiple non-historical"},
		{"partially-installed-conflict", active + strings.Replace(h1, "prefer not-installed", "user unpacked", 1), "multiple non-historical"},
		{"invalid-status", strings.Replace(h1, "install prefer not-installed", "not-installed", 1), "invalid version, architecture or status"},
		{"missing-version", strings.Replace(h1, "Version: 0.4.20\n", "", 1), "invalid version, architecture or status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := currentParseOPKGStatus([]byte(tc.raw))
			if !errors.Is(err, ErrRestorePlan) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wrong diagnostic: %v", err)
			}
		})
	}
}

func TestCurrentRootMetadataRoundTrip(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("numeric ownership requires root")
	}
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = unix.Fsetxattr(int(f.Fd()), "user.old", []byte("original"), 0); err != nil {
		t.Fatal(err)
	}
	old, err := currentReadRoot(f)
	if err != nil {
		t.Fatal(err)
	}
	restored := currentRootMetadata{UID: 0, GID: 0, Mode: 0755, Mtime: time.Unix(1600000000, 1234).UnixNano(), Attrs: map[string][]byte{"user.new": []byte("restored")}}
	if err = currentApplyRoot(f, restored); err != nil {
		t.Fatal(err)
	}
	if err = currentApplyRoot(f, old); err != nil {
		t.Fatal(err)
	}
}

// Diagnostics must retain the fail-closed checks and the sentinel identity.
func TestCurrentOPKGDiagnosticContext(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("private root-owned OPKG fixture requires root")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "lib", "opkg"), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := currentSwapStat(f)
	if err != nil {
		t.Fatal(err)
	}
	mount, err := currentSwapMount(f)
	if err != nil {
		t.Fatal(err)
	}
	l := currentSwapLayout{dev: uint64(st.Dev), mount: mount}
	const valid = "Package: example\nVersion: 1\nArchitecture: all\nStatus: install user installed\n\n"
	for _, tc := range []struct{ name, data, want string }{
		{"valid", valid, ""},
		{"duplicate-field", "Package: example\nPackage: example\nStatus: install user installed\n\n", "record 1 duplicate field Package"},
		{"missing-status", "Package: example\nVersion: 1\n\n", "record 1 missing Package=false Status=true"},
		{"duplicate-package", valid + valid, "record 2 duplicate package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(root, "lib", "opkg", "status"), []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			rows, err := currentOPKGStatus(l, f)
			if tc.want == "" {
				if err != nil || len(rows.records) != 1 || !currentPackageInstalled(rows.active["example"]) {
					t.Fatalf("valid record rejected: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrRestorePlan) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wrong diagnostic: %v", err)
			}
		})
	}
	err = currentInstallControlPackages(context.Background(), currentSwapLayout{}, nil, "", apptransaction.Plan{}, nil, nil, nil, nil)
	if !errors.Is(err, ErrRestorePlan) || !strings.Contains(err.Error(), "[validate-plan-input]") {
		t.Fatalf("phase or sentinel missing: %v", err)
	}
}

func TestCurrentOPKGOfflineArchitectureConfig(t *testing.T) {
	const target = "aarch64-3.10"
	const installed = "install user installed"
	poorbox := currentStatusFixture("poorbox", "1.37.0-2", "aarch64-3.10_kn", installed)
	base := currentStatusFixture("other", "1", target, installed)
	generic := currentStatusFixture("common", "1", "all", installed)
	history := currentStatusFixture("old", "1", "aarch64-legacy", "install prefer not-installed")
	want := "dest root /\narch all 1\narch aarch64-3.10_kn 1\narch aarch64-legacy 1\narch aarch64-3.10 10\n"
	for _, raw := range []string{poorbox + base + generic + history, history + generic + base + poorbox} {
		rows, err := currentParseOPKGStatus([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := currentOfflineOPKGConfig(rows, target)
		if err != nil || got != want {
			t.Fatalf("architecture config: %q, %v", got, err)
		}
	}
	rows, err := currentParseOPKGStatus([]byte(base + generic))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := currentOfflineOPKGConfig(rows, target); err != nil || got != "dest root /\narch all 1\narch aarch64-3.10 10\n" {
		t.Fatalf("base config changed: %q %v", got, err)
	}
	for _, arch := range []string{"", "-x", "a b", "a\tb", "a\nsrc malicious http://example.invalid", "a#b", "a/b", "a\\b", "a\"b", "a'b", "a;z", "a\x00z", "аarch64", strings.Repeat("a", 129)} {
		t.Run("invalid-"+arch, func(t *testing.T) {
			inv := &currentPackageInventory{records: map[currentPackageIdentity]currentInstalledPackage{{Name: "bad", Version: "1", Arch: arch}: {Version: "1", Arch: arch, Status: installed}}}
			if got, err := currentOfflineOPKGConfig(inv, target); !errors.Is(err, ErrRestorePlan) || got != "" {
				t.Fatalf("unsafe token admitted: %q %v", got, err)
			}
		})
	}
	if _, err := currentOfflineOPKGConfig(rows, "all"); !errors.Is(err, ErrRestorePlan) {
		t.Fatal("wrong target accepted")
	}
	if _, err := currentOfflineOPKGConfig(nil, target); !errors.Is(err, ErrRestorePlan) {
		t.Fatal("nil inventory accepted")
	}
}

func TestCurrentOPKGInventoryDiffReportsAll(t *testing.T) {
	const target = "aarch64-3.10"
	const installed = "install user installed"
	plan := apptransaction.Plan{Target: target, Packages: []apptransaction.Package{{Name: "routerforge-core", Version: "v2"}, {Name: "routerforge-admin", Version: "v2"}}}
	core := currentStatusFixture("routerforge-core", "v2", target, installed)
	admin := currentStatusFixture("routerforge-admin", "v2", target, installed)
	poorbox := currentStatusFixture("poorbox", "1.37.0-2", "aarch64-3.10_kn", installed)
	other := currentStatusFixture("other", "v1", target, installed)
	before, err := currentParseOPKGStatus([]byte(poorbox + other))
	if err != nil {
		t.Fatal(err)
	}
	after, err := currentParseOPKGStatus([]byte(core + admin + poorbox + other))
	if err != nil {
		t.Fatal(err)
	}
	if err = currentCheckControlVersions(before, after, plan); err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(other, "user installed", "hold,user installed", 1)
	after, err = currentParseOPKGStatus([]byte(core + admin + changed + currentStatusFixture("extra", "1", target, installed)))
	if err != nil {
		t.Fatal(err)
	}
	err = currentCheckControlVersions(before, after, plan)
	if err == nil {
		t.Fatal("changed records accepted")
	}
	for _, want := range []string{`(3)`, `removed "poorbox"`, `arch="aarch64-3.10_kn"`, `changed "other"`, `added "extra"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
	for i := 0; i < 20; i++ {
		if next := currentCheckControlVersions(before, after, plan); next == nil || next.Error() != err.Error() {
			t.Fatalf("nondeterministic diff: %v", next)
		}
	}
}

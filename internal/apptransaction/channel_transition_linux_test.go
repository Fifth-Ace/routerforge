//go:build linux

package apptransaction

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerChannelTargetTransition(t *testing.T) {
	dev := "1~dev.r1560.4188c19c0a6e"
	beta := "1.1.0~beta.1"
	stable := "1.2.0"
	if !WorkerCanTarget(beta, "arm64", "dev", "aarch64-3.10") || !WorkerCanTarget(dev, "arm64", "beta", "aarch64-3.10") || !WorkerCanTarget(beta, "mipsle", "beta", "mipsel-3.4") || !WorkerCanTarget(stable, "arm64", "dev", "aarch64-3.10") || !WorkerCanTarget(stable, "arm64", "beta", "aarch64-3.10") || !WorkerCanTarget(stable, "arm64", "stable", "aarch64-3.10") {
		t.Fatal("supported transition unavailable")
	}
	if WorkerCanTarget(beta, "mipsle", "dev", "aarch64-3.10") || WorkerCanTarget(beta, "mipsle", "beta", "mips-3.4") {
		t.Fatal("unsupported worker or architecture accepted")
	}
	p := fixture()
	old, e := p.Hash()
	if e != nil {
		t.Fatal(e)
	}
	p.DowngradeFrom = map[string]string{}
	if h, e := p.Hash(); e != nil || h != old {
		t.Fatal("historical hash changed", h, e)
	}
	p.DowngradeFrom[p.Packages[0].Name] = beta
	if h, e := p.Hash(); e != nil || h == old {
		t.Fatal("transition not bound", h, e)
	}
	p.DowngradeFrom["routerforge-foreign"] = beta
	if _, e := p.Hash(); e == nil {
		t.Fatal("unselected package admitted")
	}
}

func TestStablePlanIsSupportedForAllTargets(t *testing.T) {
	for _, target := range []string{"aarch64-3.10", "mips-3.4", "mipsel-3.4"} {
		if !ReleasePlanTargetSupported("stable", target) {
			t.Fatalf("stable target %s rejected", target)
		}
	}
}

// Exercise the real adapter's argv, lock, staged hash and installed-version
// verification with a fixture OPKG executable, not an actual router downgrade.
func TestVerifiedOPKGChannelTransition(t *testing.T) {
	for _, mode := range []string{"confirmed", "unconfirmed", "changed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			data := []byte("exact transition package")
			st, p := stagedFixture(t, data)
			n := 0
			setBody(t, st, p, data, 200, &n)
			if e := st.Prepare(ctx, p); e != nil {
				t.Fatal(e)
			}
			if mode != "unconfirmed" {
				st.downgradeFrom = map[string]string{p.Name: "1.1.0~beta.1"}
			}
			current := "1.1.0~beta.1"
			if mode == "changed" {
				current = "1.1.0~beta.2"
			}
			lock := store(t)
			lease, e := AcquireMutationLease(lock.dir)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Close()
			dir := t.TempDir()
			status, after, calls, bin := filepath.Join(dir, "status"), filepath.Join(dir, "next"), filepath.Join(dir, "calls"), filepath.Join(dir, "opkg")
			put := func(path, value string, perm os.FileMode) {
				t.Helper()
				if e := os.WriteFile(path, []byte(value), perm); e != nil {
					t.Fatal(e)
				}
			}
			put(status, opkgStatus(p, current, "install user installed", "aarch64-3.10"), 0600)
			put(after, opkgStatus(p, p.Version, "install user installed", "aarch64-3.10"), 0600)
			put(bin, "#!/bin/sh\ncase \"$1\" in\nstatus) cat '"+status+"';;\n--force-downgrade) [ \"$#\" = 3 ] && [ \"$2\" = install ] && [ -f \"$3\" ] || exit 8; printf '%s\\n' \"$1\" > '"+calls+"'; cp '"+after+"' '"+status+"';;\n*) exit 7;;\nesac\n", 0700)
			a, e := newVerifiedOPKG(st, lock.dir, lease, bin, func(context.Context, Package) error { return nil })
			if e != nil {
				t.Fatal(e)
			}
			e = a.Install(ctx, p)
			if mode != "confirmed" {
				if e == nil {
					t.Fatal("unconfirmed downgrade")
				}
				if _, err := os.Stat(calls); !os.IsNotExist(err) {
					t.Fatal("OPKG mutation attempted", err)
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if raw, err := os.ReadFile(calls); err != nil || strings.TrimSpace(string(raw)) != "--force-downgrade" {
				t.Fatal(string(raw), err)
			}
			if e = a.Verify(ctx, p); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestBetaProfilingIntentAfterAdmission(t *testing.T) {
	s := store(t)
	p := fixture().Packages[1]
	p.Version = "1.0.1~beta.2"
	marker := filepath.Join(s.dir, "profiling-marker")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if force, err := admittedReleaseUpgrade("beta", "1.0.1~beta.1", p.Version, ""); err != nil || force {
		t.Fatal(force, err)
	}
	if intent, err := recordProfilingIntent(s, p, "1.0.1~beta.1", marker, uint32(os.Geteuid())); err != nil || intent != "on" {
		t.Fatal(intent, err)
	}
}

//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCurrentReviewServiceInventory(t *testing.T) {
	root, f, _ := currentSwapFixture(t)
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	stage := filepath.Join(root, currentSwapWork, "opt")
	init := filepath.Join(stage, "etc/init.d")
	write := func(name, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(stage, name)
		if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(body), mode); e != nil {
			t.Fatal(e)
		}
	}
	standard := "#!/bin/sh\n. /opt/etc/init.d/rc.func\n"
	write("etc/init.d/S90routerforge", standard, 0755)
	write("etc/init.d/S91routerforge-admin", standard, 0755)
	write("etc/init.d/S20third-party", standard, 0755)
	write("etc/init.d/sub/S30custom.sh", "#!/bin/sh\nexit 0\n", 0755)
	write("etc/init.d/S40disabled", "#!/bin/sh\nexit 0\n", 0644)
	write("bin/third-party", standard, 0755)
	if e = os.Symlink("/opt/bin/third-party", filepath.Join(init, "S35link")); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink("../../bin/third-party", filepath.Join(init, "S36relative")); e != nil {
		t.Fatal(e)
	}
	got, e := currentServiceInventory(l, l.stage)
	if e != nil {
		t.Fatal(e)
	}
	want := []currentServiceSpec{{"S20third-party", true}, {"S35link", true}, {"S36relative", true}, {"S90routerforge", true}, {"S91routerforge-admin", true}, {"sub/S30custom.sh", false}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inventory %v want %v", got, want)
	}
	for _, target := range []string{"/bin/sh", "../../../escape", "S99bad"} {
		name := filepath.Join(init, "S99bad")
		if e = os.Symlink(target, name); e != nil {
			t.Fatal(e)
		}
		if _, e = currentServiceInventory(l, l.stage); e == nil {
			t.Fatalf("unsafe link accepted: %s", target)
		}
		if e = os.Remove(name); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.Chmod(filepath.Join(init, "S20third-party"), 0777); e != nil {
		t.Fatal(e)
	}
	if _, e = currentServiceInventory(l, l.stage); e == nil {
		t.Fatal("writable startup accepted")
	}
}

func TestCurrentReviewLargeStartupAndAllBlockers(t *testing.T) {
	root, f, _ := currentSwapFixture(t)
	l, err := currentSwapOpenLayout(f)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	init := filepath.Join(root, currentSwapWork, "opt", "etc/init.d")
	write := func(name, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(init, name)
		if e := os.WriteFile(p, []byte(body), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.Chmod(p, mode); e != nil {
			t.Fatal(e)
		}
	}
	standard := "#!/bin/sh\n. /opt/etc/init.d/rc.func\n"
	large := standard + strings.Repeat("# large script\n", currentGuardMax/15+100)
	write("S90routerforge", standard, 0755)
	write("S91routerforge-admin", standard, 0755)
	write("S99large", large, 0755)
	if e := os.Symlink("S99large", filepath.Join(init, "S98link")); e != nil {
		t.Fatal(e)
	}
	got, err := currentServiceInventory(l, l.stage)
	want := []currentServiceSpec{{"S90routerforge", true}, {"S91routerforge-admin", true}, {"S98link", false}, {"S99large", false}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	write("S10writable", standard, 0777)
	write("S11setuid", standard, 0755)
	if e := os.Chmod(filepath.Join(init, "S11setuid"), 0755|os.ModeSetuid); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("/bin/sh", filepath.Join(init, "S12outside")); e != nil {
		t.Fatal(e)
	}
	write("S90routerforge", large, 0755)
	got, err = currentServiceInventory(l, l.stage)
	if err == nil || got != nil || !errors.Is(err, ErrOffline) {
		t.Fatal(got, err)
	}
	for _, part := range []string{"S10writable", "S11setuid", "S12outside", "S90routerforge", "mode=", "outside /opt", "inspection limit"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("missing %q in %v", part, err)
		}
	}
}

func TestCurrentReviewServiceOrderAndFailure(t *testing.T) {
	scripts := []currentServiceSpec{{"S20third", true}, {"S30off", true}, {"S90routerforge", true}, {"S91routerforge-admin", true}, {"S99custom", false}}
	var calls []string
	run := func(_ context.Context, s currentServiceSpec, action, caller string) (int, string, error) {
		if caller != "RouterForge" {
			t.Fatal(caller)
		}
		calls = append(calls, action+":"+s.Name)
		if s.Name == "S30off" {
			if action == "start" {
				return 8, "", nil
			}
			return 1, "", nil
		}
		return 0, "", nil
	}
	started, e := currentStartWith(context.Background(), scripts, "RouterForge", run)
	if e != nil || len(started) != 4 || started["S30off"] {
		t.Fatal(started, e)
	}
	if e = currentStopWith(context.Background(), scripts, "RouterForge", run); e != nil {
		t.Fatal(e)
	}
	for i, s := range scripts {
		if calls[i] != "start:"+s.Name || calls[len(calls)-1-i] != "stop:"+s.Name {
			t.Fatal(calls)
		}
	}
	calls = nil
	fail := func(_ context.Context, s currentServiceSpec, action, caller string) (int, string, error) {
		calls = append(calls, s.Name)
		if s.Name == "S90routerforge" {
			return 17, "", nil
		}
		return 0, "", nil
	}
	if _, e = currentStartWith(context.Background(), scripts, "RouterForge", fail); e == nil || len(calls) != len(scripts) {
		t.Fatal("start failure hidden", calls, e)
	}
	calls = nil
	optionalFailure := func(ctx context.Context, s currentServiceSpec, action, caller string) (int, string, error) {
		if s.Name == "S20third" {
			return 17, "", nil
		}
		return run(ctx, s, action, caller)
	}
	started, e = currentStartWith(context.Background(), scripts, "RouterForge", optionalFailure)
	if ok, attempted := started["S20third"]; e != nil || ok || !attempted || !started["S91routerforge-admin"] {
		t.Fatal("optional failure prevented management startup or lost the warning", started, e)
	}
	calls = nil
	if e = currentStopWith(context.Background(), scripts, "RouterForge", fail); e == nil || len(calls) != len(scripts) {
		t.Fatal("stop skipped later scripts", calls, e)
	}
	for _, tc := range []struct {
		code           int
		out            string
		verified, dead bool
	}{{0, "Checking a... \x1b[1;32malive.\x1b[m\n", true, false}, {0, "Checking a... dead.\nChecking b... alive.\n", false, true}, {0, "unsupported", false, false}, {1, "Checking a... alive.", false, true}} {
		a, b := currentNativeCheck(tc.code, tc.out)
		if a != tc.verified || b != tc.dead {
			t.Fatal(tc, a, b)
		}
	}
}

func TestCurrentReviewRealShellArguments(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"S10test", "S20test.sh"} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n[ \"$1\" = check ] || exit 9\n[ \"$2\" = 'firmware caller' ] || exit 10\nprintf 'Checking demo... alive.\\n'\n"), 0755); e != nil {
			t.Fatal(e)
		}
		code, out, e := currentRunServiceAt(context.Background(), dir, currentServiceSpec{Name: name}, "check", "firmware caller")
		ok, _ := currentNativeCheck(code, out)
		if e != nil || !ok {
			t.Fatal(name, code, out, e)
		}
	}
}

func TestCurrentReviewAbortAndFailureReceipt(t *testing.T) {
	for _, mode := range []string{"pre-plan", "plan-before-move", "moved", "restart-failed"} {
		t.Run(mode, func(t *testing.T) {
			root, f, key := currentSwapFixture(t)
			l, e := currentSwapOpenLayout(f)
			if e != nil {
				t.Fatal(e)
			}
			defer l.close()
			id, e := currentSwapIdentity(l)
			if e != nil {
				t.Fatal(e)
			}
			if e = currentSwapSave(l.work, currentControlReadyReceipt, key, currentStagePlan{Layout: id}); e != nil {
				t.Fatal(e)
			}
			if mode == "plan-before-move" || mode == "moved" {
				if e = currentSwapPrepare(f, key); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "moved" {
				if e = currentSwapResume(context.Background(), f, key, false, currentFixtureQuiescent, nil); e != nil {
					t.Fatal(e)
				}
			}
			called := false
			e = currentAbortBeforeSwitch(l, key, true, func() (bool, error) {
				called = true
				if mode == "restart-failed" {
					return false, errors.New("service error")
				}
				return true, nil
			})
			if mode == "moved" || mode == "restart-failed" {
				if e == nil || called != (mode == "restart-failed") {
					t.Fatal("unsafe abort", e, called)
				}
				if a, _, e := currentLiveGuard(l); e != nil || !a {
					t.Fatal("guard released", e)
				}
			} else {
				if e != nil || !called {
					t.Fatal("old tree not restarted", e)
				}
				if a, p, e := currentLiveGuard(l); e != nil || a || p {
					t.Fatal("guard retained", e)
				}
				raw, e := os.ReadFile(filepath.Join(root, "bin/data"))
				if e != nil || string(raw) != root {
					t.Fatal("old tree changed", e)
				}
			}
			if e = currentRecordActivationFailure(l.work, key); e != nil {
				t.Fatal(e)
			}
			if e = currentRecordActivationFailure(l.work, key); e != nil {
				t.Fatal(e)
			}
			if e = currentCanDiscardFailed(l, key); (e == nil) != (mode == "pre-plan") {
				t.Fatal("incorrect discard authorization", e)
			}
			if mode == "plan-before-move" {
				var o currentBootOutcome
				if e = currentSwapLoad(l.work, currentBootOutcomeFile, key, &o); e != nil || o.Restored || !o.Unverified {
					t.Fatal(o, e)
				}
			}
			if failed, e := currentActivationFailed(l.work, make([]byte, 32)); e == nil || failed {
				t.Fatal("unauthenticated receipt accepted")
			}
		})
	}
}

func TestCurrentReviewActivationLockInheritance(t *testing.T) {
	if root := os.Getenv("RF_TEST_LOCK_ROOT"); root != "" {
		f, e := os.Open(root)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		l, e := currentSwapOpenLayout(f)
		if e != nil {
			t.Fatal(e)
		}
		defer l.close()
		lock, e := currentActivationLock(l, true)
		if e != nil {
			t.Fatal(e)
		}
		defer lock.Close()
		fmt.Println("LOCK-INHERITED")
		time.Sleep(500 * time.Millisecond)
		return
	}
	root, f, _ := currentSwapFixture(t)
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	lock, e := currentActivationLock(l, false)
	if e != nil {
		t.Fatal(e)
	}
	// Child receives fd 4; fd 3 is an unrelated descriptor as in production.
	cmd := exec.Command(os.Args[0], "-test.run", "^TestCurrentReviewActivationLockInheritance$")
	cmd.Env = append(os.Environ(), "RF_TEST_LOCK_ROOT="+root)
	cmd.ExtraFiles = []*os.File{f, lock}
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		lock.Close()
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		lock.Close()
		t.Fatal(e)
	}
	lock.Close()
	if second, e := currentActivationLock(l, false); e == nil {
		second.Close()
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal("dispatch lock gap")
	}
	buf := make([]byte, 64)
	n, e := pipe.Read(buf)
	if e != nil || !strings.Contains(string(buf[:n]), "LOCK-INHERITED") {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal(string(buf[:n]), e)
	}
	if e = cmd.Wait(); e != nil {
		t.Fatal(e)
	}
	second, e := currentActivationLock(l, false)
	if e != nil {
		t.Fatal(e)
	}
	second.Close()
}

func TestCurrentReviewQuiescenceWait(t *testing.T) {
	calls := 0
	e := currentWaitQuiescent(context.Background(), func(context.Context) error {
		calls++
		if calls == 1 {
			return errCurrentVolumeInUse
		}
		return nil
	})
	if e != nil || calls != 2 {
		t.Fatal(calls, e)
	}
	calls = 0
	e = currentWaitQuiescent(context.Background(), func(context.Context) error { calls++; return unix.EIO })
	if !errors.Is(e, unix.EIO) || calls != 1 {
		t.Fatal(calls, e)
	}
}

func TestCurrentReviewNormalizeStagedStartupOwners(t *testing.T) {
	for _, scenario := range []string{"eligible", "hardlink", "symlink-target", "required", "writable", "special", "acl", "live-only"} {
		t.Run(scenario, func(t *testing.T) {
			root, f, key := currentSwapFixture(t)
			l, err := currentSwapOpenLayout(f)
			if err != nil {
				t.Fatal(err)
			}
			defer l.close()
			stage := filepath.Join(root, currentSwapWork, "opt", "etc/init.d")
			live := filepath.Join(root, "etc/init.d")
			body := []byte("#!/bin/sh\nexit 0\n")
			for _, dir := range []string{stage, live} {
				for _, n := range []string{"S90routerforge", "S91routerforge-admin"} {
					if e := os.WriteFile(filepath.Join(dir, n), body, 0755); e != nil {
						t.Fatal(e)
					}
				}
			}
			p := filepath.Join(stage, "S99test")
			if scenario == "required" {
				p = filepath.Join(stage, "S90routerforge")
			}
			if scenario == "live-only" {
				p = filepath.Join(live, "S99test")
			}
			if err = os.WriteFile(p, body, 0755); err != nil {
				t.Fatal(err)
			}
			if err = os.Chown(p, 1001, 1002); err != nil {
				t.Fatal(err)
			}
			if scenario == "hardlink" {
				if err = os.Link(p, p+".link"); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "symlink-target" {
				if err = os.Rename(p, filepath.Join(stage, "target")); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink("target", p); err != nil {
					t.Fatal(err)
				}
				p = filepath.Join(stage, "target")
			}
			if scenario == "writable" {
				if err = os.Chmod(p, 0775); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "special" {
				if err = os.Chmod(p, 0755|os.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "acl" {
				// Linux POSIX ACL xattr v2: owner rwx, named user r--,
				// group r-x, mask r-x, others r-x. Mode still 0755.
				acl := []byte{2, 0, 0, 0, 1, 0, 7, 0, 255, 255, 255, 255, 2, 0, 4, 0, 234, 3, 0, 0, 4, 0, 5, 0, 255, 255, 255, 255, 16, 0, 5, 0, 255, 255, 255, 255, 32, 0, 5, 0, 255, 255, 255, 255}
				if e := unix.Setxattr(p, "system.posix_acl_access", acl, 0); e != nil {
					t.Fatal(e)
				}
			}
			if scenario == "eligible" {
				if e := unix.Setxattr(p, "user.rf-test", []byte("keep"), 0); e != nil {
					t.Fatal(e)
				}
			}
			var before, after unix.Stat_t
			if err = unix.Stat(p, &before); err != nil {
				t.Fatal(err)
			}
			if scenario == "live-only" {
				if _, err = currentServiceInventory(l, l.live); err == nil {
					t.Fatal("unsafe live startup accepted")
				}
				changes := []currentStartupOwnerChange{}
				if _, err = currentServiceInventoryMode(l, l.live, &changes); err == nil {
					t.Fatal("live normalization accepted")
				}
				if err = unix.Stat(p, &after); err != nil || after.Uid != 1001 {
					t.Fatal(after, err)
				}
				return
			}
			if _, err = currentServiceInventory(l, l.stage); err == nil {
				t.Fatal("strict inventory accepted non-root startup")
			}
			err = currentNormalizeStagedStartup(l, key)
			if scenario != "eligible" {
				if scenario == "required" {
					if err == nil {
						t.Fatal("invalid required script accepted")
					}
				} else {
					if err != nil {
						t.Fatal("optional script blocked restore", err)
					}
					scripts, warnings, e := currentServiceInventoryForRestore(l, l.stage)
					if e != nil || len(warnings) == 0 {
						t.Fatal("optional script warning missing", scripts, warnings, e)
					}
					for _, spec := range scripts {
						if spec.Name == "S99test" {
							t.Fatal("unsafe optional script scheduled for execution")
						}
					}
				}
				if e := unix.Stat(p, &after); e != nil || after.Uid != 1001 {
					t.Fatal(after, e)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = unix.Stat(p, &after); err != nil || after.Uid != 0 || after.Gid != 1002 || after.Mode != before.Mode || after.Ino != before.Ino || after.Mtim != before.Mtim {
				t.Fatal(after, err)
			}
			got, e := os.ReadFile(p)
			if e != nil || string(got) != string(body) {
				t.Fatal(string(got), e)
			}
			var attr [16]byte
			n, e := unix.Getxattr(p, "user.rf-test", attr[:])
			if e != nil || string(attr[:n]) != "keep" {
				t.Fatalf("user xattr not retained: %d %v", n, e)
			}
			var receipt []currentStartupOwnerChange
			if e = currentSwapLoad(l.work, currentStartupOwnerReceipt, key, &receipt); e != nil || len(receipt) != 1 || receipt[0].PreviousUID != 1001 || receipt[0].Path != "etc/init.d/S99test" {
				t.Fatal(receipt, e)
			}
			if _, e = currentServiceInventory(l, l.stage); e != nil {
				t.Fatal(e)
			}
		})
	}
}

// Exercise the exact native error branch without requiring a Keenetic kernel.
// A real ACL is covered separately by NormalizeStagedStartupOwners/acl.
func TestCurrentReviewStartupOwnerAttributeAdmission(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "script-")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, tc := range []struct {
		name           string
		attrs          map[string][]byte
		listErr        error
		aclErr, capErr error
		ok             bool
	}{
		{"absent", nil, nil, unix.ENODATA, unix.ENODATA, true},
		{"native-acl-unsupported", nil, nil, unix.EOPNOTSUPP, unix.ENODATA, true},
		{"native-both-unsupported", map[string][]byte{"user.test": []byte("kept")}, nil, unix.EOPNOTSUPP, unix.EOPNOTSUPP, true},
		{"actual-acl", nil, nil, nil, unix.ENODATA, false},
		{"actual-capability", nil, nil, unix.ENODATA, nil, false},
		{"listed-acl", map[string][]byte{"system.posix_acl_access": {1}}, nil, unix.EOPNOTSUPP, unix.ENODATA, false},
		{"listed-capability", map[string][]byte{"security.capability": {1}}, nil, unix.ENODATA, unix.EOPNOTSUPP, false},
		{"enumeration-unsupported", nil, unix.EOPNOTSUPP, unix.EOPNOTSUPP, unix.ENODATA, false},
		{"enumeration-denied", nil, unix.EACCES, unix.ENODATA, unix.ENODATA, false},
		{"probe-denied", nil, nil, unix.EACCES, unix.ENODATA, false},
		{"probe-io", nil, nil, unix.ENODATA, unix.EIO, false},
		{"probe-invalid", nil, nil, unix.EINVAL, unix.ENODATA, false},
		{"probe-bad-fd", nil, nil, unix.EBADF, unix.ENODATA, false},
		{"probe-range", nil, nil, unix.ERANGE, unix.ENODATA, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := func(path string, link bool) (map[string][]byte, error) {
				if path != fdPath(f) || link {
					t.Fatal("not a pinned regular file")
				}
				return tc.attrs, tc.listErr
			}
			get := func(fd int, name string, b []byte) (int, error) {
				if fd != int(f.Fd()) || b != nil {
					t.Fatal("invalid attribute probe")
				}
				if name == "system.posix_acl_access" {
					return 0, tc.aclErr
				}
				if name == "security.capability" {
					return 0, tc.capErr
				}
				t.Fatalf("unexpected attribute %s", name)
				return 0, unix.EINVAL
			}
			got, err := currentStartupOwnerAttrs(f, list, get)
			if (err == nil) != tc.ok {
				t.Fatalf("got %v, want success=%v", err, tc.ok)
			}
			if tc.ok && !reflect.DeepEqual(got, tc.attrs) {
				t.Fatal("attributes not retained")
			}
			if !tc.ok && !errors.Is(err, ErrOffline) {
				t.Fatal("wrong failure contract", err)
			}
		})
	}
}

func TestCurrentReviewIncompletePreparationStatus(t *testing.T) {
	for _, tc := range []struct {
		name, marker, want         string
		key, corrupt, armed, ready bool
	}{
		{name: "missing-key", want: "incomplete"},
		{name: "key-before-worker-receipt", key: true, want: "incomplete"},
		{name: "corrupt-worker-receipt", key: true, corrupt: true},
		{name: "activation-intent", key: true, marker: currentActivationReceipt, want: "recovery_required"},
		{name: "namespace-plan", key: true, marker: currentSwapPlanFile, want: "recovery_required"},
		{name: "reverse-plan", key: true, marker: currentSwapReverseFile, want: "recovery_required"},
		{name: "boot-attempt", key: true, marker: currentBootAttemptFile, want: "recovery_required"},
		{name: "boot-outcome", key: true, marker: currentBootOutcomeFile, want: "recovery_required"},
		{name: "activation-failed", key: true, marker: currentActivationFailureFile, want: "recovery_required"},
		{name: "armed-guard", key: true, armed: true, want: "recovery_required"},
		{name: "complete-receipt", key: true, ready: true, want: "prepared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, f, key := currentSwapFixture(t)
			l, err := currentSwapOpenLayout(f)
			if err != nil {
				t.Fatal(err)
			}
			defer l.close()
			if !tc.armed {
				if err = currentGuardDisarm(l, l.live); err != nil {
					t.Fatal(err)
				}
			}
			work := filepath.Join(root, currentSwapWork)
			if tc.key {
				if err = os.WriteFile(filepath.Join(work, currentKeyFile), key, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.corrupt {
				if err = os.WriteFile(filepath.Join(work, currentWorkerReceipt), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.marker != "" {
				if err = os.WriteFile(filepath.Join(work, tc.marker), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.ready {
				digest := strings.Repeat("a", 64)
				if err = currentSwapSave(l.work, currentWorkerReceipt, key, currentWorkerPlan{1, digest, digest}); err != nil {
					t.Fatal(err)
				}
			}
			got, err := currentRestoreStatusAt(f)
			if tc.corrupt {
				if err == nil || got != "" {
					t.Fatalf("corrupt receipt classified as %q: %v", got, err)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("status=%q err=%v want=%q", got, err, tc.want)
			}
		})
	}
}

func TestCurrentRestoreInventorySkipsOptionalOnly(t *testing.T) {
	root, f, _ := currentSwapFixture(t)
	l, err := currentSwapOpenLayout(f)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	dir := filepath.Join(root, currentSwapWork, "opt", "etc/init.d")
	for _, name := range []string{"S90routerforge", "S91routerforge-admin"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/bin/sh", filepath.Join(dir, "S99outside")); err != nil {
		t.Fatal(err)
	}
	scripts, warnings, err := currentServiceInventoryForRestore(l, l.stage)
	if err != nil || len(warnings) != 1 || len(scripts) != 2 || !strings.Contains(warnings[0].Error(), "S99outside") {
		t.Fatal(scripts, warnings, err)
	}
	if err := os.Remove(filepath.Join(dir, "S90routerforge")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := currentServiceInventoryForRestore(l, l.stage); err == nil {
		t.Fatal("required script missing but accepted")
	}
}

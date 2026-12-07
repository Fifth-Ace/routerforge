//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func applyFixture(t *testing.T) (Store, string, string) {
	t.Helper()
	s, p := fixture(t)
	ctx := context.Background()
	if e := os.WriteFile(filepath.Join(p, "second"), []byte("archive second"), 0640); e != nil {
		t.Fatal(e)
	}
	r, e := s.CaptureEncrypted(ctx, []string{p}, testKey, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"config", "second"} {
		if e = os.WriteFile(filepath.Join(p, n), []byte("live "+n), 0640); e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(filepath.Join(p, n), 0640); e != nil {
			t.Fatal(e)
		}
	}
	stage, e := s.RestoreStage(ctx, r.Archive.Name, testKey, r.SHA256, nil, true, nil)
	if e != nil {
		t.Fatal(e)
	}
	return s, p, filepath.Base(stage.Directory)
}
func expectFile(t *testing.T, p, content string) {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil || string(b) != content {
		t.Fatalf("%s: %q, %v", p, b, e)
	}
}
func TestApplyRestoreAndPersistentRollback(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx := context.Background()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil || len(plan.Files) != 2 {
		t.Fatal(plan, e)
	}
	expectFile(t, filepath.Join(p, "config"), "live config")
	if _, e = s.Apply(ctx, stage, strings.Repeat("a", 64), nil); e == nil {
		t.Fatal("wrong digest accepted")
	}
	result, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil || result.State != "committed" {
		t.Fatal(result, e)
	}
	expectFile(t, filepath.Join(p, "config"), "secret config")
	expectFile(t, filepath.Join(p, "second"), "archive second")
	st, e := os.Stat(filepath.Join(p, "config"))
	if e != nil || st.Mode().Perm() != 0640 {
		t.Fatal(st, e)
	}
	for i, a := range plan.Files {
		expectFile(t, filepath.Join(s.Dir, result.ID, oldName(i)), "live "+filepath.Base(a.Path))
	}
	restarted := Store{s.Root, s.Dir}
	rows, e := restarted.ApplyJournals()
	if e != nil || len(rows) != 1 || rows[0].State != "committed" {
		t.Fatal(rows, e)
	}
	result, e = restarted.RollbackApply(ctx, result.ID)
	if e != nil || result.State != "rolled_back" {
		t.Fatal(result, e)
	}
	expectFile(t, filepath.Join(p, "config"), "live config")
	expectFile(t, filepath.Join(p, "second"), "live second")
	if e = restarted.ForgetApply(result.ID); e != nil {
		t.Fatal(e)
	}
	rows, e = restarted.ApplyJournals()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
}
func TestApplyRejectsStalePreview(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx := context.Background()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(p, "config"), []byte("newer"), 0640); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(ctx, stage, plan.Digest, nil); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	expectFile(t, filepath.Join(p, "config"), "newer")
	expectFile(t, filepath.Join(p, "second"), "live second")
	j, e := s.ApplyJournals()
	if e != nil || len(j) != 0 {
		t.Fatal(j, e)
	}
}
func TestApplyCancellationRollsBack(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Apply(ctx, stage, plan.Digest, func(n int, _ int64) {
		if n == 1 {
			expectFile(t, filepath.Join(p, "config"), "secret config")
			cancel()
		}
	})
	if !errors.Is(e, context.Canceled) || r.State != "rolled_back" {
		t.Fatal(r, e)
	}
	expectFile(t, filepath.Join(p, "config"), "live config")
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyConflictPreservesExternalEditAndRestoresOtherFiles(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx := context.Background()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Apply(ctx, stage, plan.Digest, func(n int, _ int64) {
		if n == 1 {
			if e := os.WriteFile(filepath.Join(p, "second"), []byte("external change"), 0640); e != nil {
				t.Fatal(e)
			}
		}
	})
	if !errors.Is(e, ErrApplyRecovery) || r.State != "recovery_required" {
		t.Fatal(r, e)
	}
	expectFile(t, filepath.Join(p, "config"), "live config")
	expectFile(t, filepath.Join(p, "second"), "external change")
	if e = s.ForgetApply(r.ID); !errors.Is(e, ErrApplyRecovery) {
		t.Fatal(e)
	}
	fresh, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(ctx, stage, fresh.Digest, nil); !errors.Is(e, ErrApplyRecovery) {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(p, "second"), []byte("live second"), 0640); e != nil {
		t.Fatal(e)
	}
	j, e := s.RollbackApply(ctx, r.ID)
	if e != nil || j.State != "rolled_back" {
		t.Fatal(j, e)
	}
}
func TestApplyRejectsUnsafeTargets(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "executable", "missing-parent", "dangling-link", "stage-tamper", "writable-parent", "xattr"} {
		t.Run(kind, func(t *testing.T) {
			s, p, stage := applyFixture(t)
			ctx := context.Background()
			target := filepath.Join(p, "config")
			var e error
			switch kind {
			case "symlink":
				e = os.Remove(target)
				if e == nil {
					e = os.Symlink(filepath.Join(p, "second"), target)
				}
			case "hardlink":
				e = os.Link(target, filepath.Join(p, "alias"))
			case "executable":
				e = os.Chmod(target, 0755)
			case "missing-parent":
				e = os.RemoveAll(p)
			case "dangling-link":
				e = os.Remove(target)
				if e == nil {
					e = os.Symlink(filepath.Join(p, "absent"), target)
				}
			case "stage-tamper":
				e = os.WriteFile(filepath.Join(s.Dir, stage, "opt/etc/service/config"), []byte("tamper"), 0600)
			case "writable-parent":
				e = os.Chmod(p, 0777)
			case "xattr":
				e = syscall.Setxattr(target, "user.rf-test", []byte("1"), 0)
				if errors.Is(e, syscall.ENOTSUP) {
					t.Skip("filesystem xattrs unavailable")
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.PreviewApply(ctx, stage); e == nil {
				t.Fatal("unsafe target accepted")
			}
		})
	}
	for _, p := range []string{"opt/etc/routerforge/config", "opt/etc/init.d/S99demo", "opt/lib/opkg/status", "opt/bin/daemon", "opt/etc/passwd", "opt/var/lib/routerforge/data", "opt/etc/../x", "opt/etc/service/.hidden", "opt/etc/dropbear/key"} {
		if allowedLivePath(p) {
			t.Fatal(p)
		}
	}
}
func TestApplyPersistentInterruptedJournal(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx := context.Background()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil {
		t.Fatal(e)
	}
	d, e := s.dir(false)
	if e != nil {
		t.Fatal(e)
	}
	dir, e := openApplyDir(d, r.ID)
	if e != nil {
		t.Fatal(e)
	}
	r.State = "applying"
	if e = saveApplyReceipt(dir, r); e != nil {
		t.Fatal(e)
	}
	dir.Close()
	d.Close()
	restarted := Store{s.Root, s.Dir}
	j, e := restarted.RollbackApply(ctx, r.ID)
	if e != nil || j.State != "rolled_back" {
		t.Fatal(j, e)
	}
	expectFile(t, filepath.Join(p, "config"), "live config")
	expectFile(t, filepath.Join(p, "second"), "live second")
}

func TestApplyCrashChild(t *testing.T) {
	if os.Getenv("RF_APPLY_CRASH_TEST") != "yes" {
		return
	}
	s := Store{Root: os.Getenv("RF_APPLY_ROOT"), Dir: os.Getenv("RF_APPLY_STORE")}
	_, e := s.Apply(context.Background(), os.Getenv("RF_APPLY_STAGE"), os.Getenv("RF_APPLY_DIGEST"), func(n int, _ int64) {
		if n == 1 {
			os.Exit(73)
		}
	})
	t.Fatalf("expected injected exit, got %v", e)
}
func TestApplyActualProcessExitRecovery(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx := context.Background()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestApplyCrashChild$")
	cmd.Env = append(os.Environ(), "RF_APPLY_CRASH_TEST=yes", "RF_APPLY_ROOT="+s.Root, "RF_APPLY_STORE="+s.Dir, "RF_APPLY_STAGE="+stage, "RF_APPLY_DIGEST="+plan.Digest)
	out, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 73 {
		t.Fatalf("unexpected exit: %v %s", e, out)
	}
	expectFile(t, filepath.Join(p, "config"), "secret config")
	expectFile(t, filepath.Join(p, "second"), "live second")
	rows, e := s.ApplyJournals()
	if e != nil || len(rows) != 1 || rows[0].State != "applying" {
		t.Fatal(rows, e)
	}
	next, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(ctx, stage, next.Digest, nil); !errors.Is(e, ErrApplyRecovery) {
		t.Fatal(e)
	}
	r, e := s.RollbackApply(ctx, rows[0].ID)
	if e != nil || r.State != "rolled_back" {
		t.Fatal(r, e)
	}
	expectFile(t, filepath.Join(p, "config"), "live config")
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyCorruptSafetyCopyDoesNotOverwrite(t *testing.T) {
	s, p, stage := applyFixture(t)
	ctx := context.Background()
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.Dir, r.ID, oldName(0)), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	j, e := s.RollbackApply(ctx, r.ID)
	if !errors.Is(e, ErrApplyRecovery) || j.State != "recovery_required" {
		t.Fatal(j, e)
	}
	expectFile(t, filepath.Join(p, "config"), "secret config")
	expectFile(t, filepath.Join(p, "second"), "live second")
}

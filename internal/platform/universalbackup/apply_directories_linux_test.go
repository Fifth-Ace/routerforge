//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func directoryFixture(t *testing.T) (Store, string, string) {
	t.Helper()
	s, p := fixture(t)
	nested := filepath.Join(p, "nested", "data")
	if e := os.MkdirAll(nested, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(nested, "settings"), []byte("nested data"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	r, e := s.CaptureEncrypted(ctx, []string{p}, testKey, nil)
	if e != nil {
		t.Fatal(e)
	}
	stage, e := s.RestoreStage(ctx, r.Archive.Name, testKey, r.SHA256, nil, true, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.RemoveAll(p); e != nil {
		t.Fatal(e)
	}
	return s, p, filepath.Base(stage.Directory)
}
func blockedDirectoryPlan(t *testing.T, s Store, stage string) ApplyPlan {
	t.Helper()
	plan, e := s.PreviewApply(context.Background(), stage)
	if !errors.Is(e, ErrApplyConflict) || !canPrepareDirectories(plan) || !validDigest(plan.Digest) {
		t.Fatal(plan, e)
	}
	return plan
}
func TestPrepareDirectoriesAndRestore(t *testing.T) {
	s, p, stage := directoryFixture(t)
	ctx := context.Background()
	plan := blockedDirectoryPlan(t, s, stage)
	if len(plan.Directories) != 3 || len(plan.Files) != 2 || plan.Directories[0].Path != "opt/etc/service" || plan.Directories[2].Path != "opt/etc/service/nested/data" {
		t.Fatal(plan)
	}
	expectAbsent(t, p)
	if _, e := s.Apply(ctx, stage, plan.Digest, nil); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	if _, e := s.PrepareApplyDirectories(ctx, stage, strings.Repeat("a", 64), nil); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	expectAbsent(t, p)
	prepared, e := s.PrepareApplyDirectories(ctx, stage, plan.Digest, nil)
	if e != nil || len(prepared.Created) != 3 {
		t.Fatal(prepared, e)
	}
	for _, rel := range []string{"", "nested", "nested/data"} {
		st, e := os.Stat(filepath.Join(p, rel))
		if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
			t.Fatal(st, e)
		}
	}
	expectAbsent(t, filepath.Join(p, "config"))
	if _, e = s.PrepareApplyDirectories(ctx, stage, plan.Digest, nil); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	next, e := s.PreviewApply(ctx, stage)
	if e != nil || len(next.Directories) != 0 || len(next.Files) != 2 || !next.Files[0].Missing || !next.Files[1].Missing {
		t.Fatal(next, e)
	}
	j, e := s.Apply(ctx, stage, next.Digest, nil)
	if e != nil || j.State != "committed" {
		t.Fatal(j, e)
	}
	expectFile(t, filepath.Join(p, "config"), "secret config")
	expectFile(t, filepath.Join(p, "nested", "data", "settings"), "nested data")
	j, e = s.RollbackApply(ctx, j.ID)
	if e != nil || j.State != "rolled_back" {
		t.Fatal(j, e)
	}
	expectAbsent(t, filepath.Join(p, "config"))
	expectAbsent(t, filepath.Join(p, "nested", "data", "settings"))
	if st, e := os.Stat(filepath.Join(p, "nested", "data")); e != nil || !st.IsDir() {
		t.Fatal(st, e)
	}
}
func TestPrepareDirectoriesRefusesUnsafeOrStale(t *testing.T) {
	for _, kind := range []string{"symlink", "file", "writable", "missing-root", "changed-anchor", "changed-stage"} {
		t.Run(kind, func(t *testing.T) {
			s, p, stage := directoryFixture(t)
			ctx := context.Background()
			plan := blockedDirectoryPlan(t, s, stage)
			outside := t.TempDir()
			var e error
			switch kind {
			case "symlink":
				e = os.Symlink(outside, p)
			case "file":
				e = os.WriteFile(p, []byte("external"), 0600)
			case "writable":
				e = os.Chmod(filepath.Dir(p), 0777)
			case "missing-root":
				e = os.Remove(filepath.Dir(p))
			case "changed-anchor":
				e = os.Rename(filepath.Dir(p), filepath.Join(s.Root, "old-etc"))
				if e == nil {
					e = os.Mkdir(filepath.Dir(p), 0700)
				}
			case "changed-stage":
				e = os.WriteFile(filepath.Join(s.Dir, stage, "opt/etc/service/config"), []byte("tamper"), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			if result, e := s.PrepareApplyDirectories(ctx, stage, plan.Digest, nil); e == nil || len(result.Created) != 0 {
				t.Fatal(result, e)
			}
			rows, e := os.ReadDir(outside)
			if e != nil || len(rows) != 0 {
				t.Fatal(rows, e)
			}
			if kind == "file" {
				expectFile(t, p, "external")
			}
		})
	}
}
func TestPrepareDirectoriesCancellationAndExternalCollision(t *testing.T) {
	for _, kind := range []string{"cancel", "collision"} {
		t.Run(kind, func(t *testing.T) {
			s, p, stage := directoryFixture(t)
			plan := blockedDirectoryPlan(t, s, stage)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r, e := s.PrepareApplyDirectories(ctx, stage, plan.Digest, func(n int, _ int64) {
				if n == 1 {
					if kind == "cancel" {
						cancel()
					} else {
						if err := os.Mkdir(filepath.Join(p, "nested"), 0750); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(p, "nested", "external"), []byte("keep"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
			if e == nil || len(r.Created) != 1 || r.Created[0] != "opt/etc/service" {
				t.Fatal(r, e)
			}
			expectAbsent(t, filepath.Join(p, "config"))
			if kind == "collision" {
				expectFile(t, filepath.Join(p, "nested", "external"), "keep")
				st, e := os.Stat(filepath.Join(p, "nested"))
				if e != nil || st.Mode().Perm() != 0750 {
					t.Fatal(st, e)
				}
			}
			// A fresh preview may prepare only the remaining missing directories.
			fresh := blockedDirectoryPlan(t, s, stage)
			if len(fresh.Directories) >= len(plan.Directories) {
				t.Fatal(fresh)
			}
		})
	}
}
func TestPrepareDirectoriesBlockedByOtherConflict(t *testing.T) {
	s, p, stage := directoryFixture(t)
	if e := os.Mkdir(p, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "config"), []byte("executable"), 0700); e != nil {
		t.Fatal(e)
	}
	plan, e := s.PreviewApply(context.Background(), stage)
	if !errors.Is(e, ErrApplyConflict) || len(plan.Directories) == 0 || plan.Digest != "" || canPrepareDirectories(plan) {
		t.Fatal(plan, e)
	}
	expectAbsent(t, filepath.Join(p, "nested"))
}

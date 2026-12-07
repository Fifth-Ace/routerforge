//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func missingFixture(t *testing.T) (Store, string, string, ApplyPlan) {
	t.Helper()
	s, p, stage := applyFixture(t)
	if e := os.Remove(filepath.Join(p, "config")); e != nil {
		t.Fatal(e)
	}
	plan, e := s.PreviewApply(context.Background(), stage)
	if e != nil || len(plan.Files) != 2 || !plan.Files[0].Missing || plan.Files[1].Missing {
		t.Fatal(plan, e)
	}
	return s, p, stage, plan
}
func expectAbsent(t *testing.T, p string) {
	t.Helper()
	if _, e := os.Lstat(p); !os.IsNotExist(e) {
		t.Fatalf("expected absence: %s %v", p, e)
	}
}
func TestApplyMissingAndRollback(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	target := filepath.Join(p, "config")
	expectAbsent(t, target)
	j, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil || j.State != "committed" {
		t.Fatal(j, e)
	}
	expectFile(t, target, "secret config")
	st, e := os.Stat(target)
	if e != nil || st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Nlink != 2 {
		t.Fatal(st, e)
	}
	expectFile(t, filepath.Join(p, "second"), "archive second")
	j, e = s.RollbackApply(ctx, j.ID)
	if e != nil || j.State != "rolled_back" {
		t.Fatal(j, e)
	}
	expectAbsent(t, target)
	expectFile(t, filepath.Join(p, "second"), "live second")
	if e = s.ForgetApply(j.ID); e != nil {
		t.Fatal(e)
	}
}
func TestApplyMissingForgetKeepsLiveFile(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	target := filepath.Join(p, "config")
	j, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.ForgetApply(j.ID); e != nil {
		t.Fatal(e)
	}
	expectFile(t, target, "secret config")
	st, e := os.Stat(target)
	if e != nil || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		t.Fatal(st, e)
	}
}
func TestApplyMissingRejectsNewTargetAfterPreview(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	target := filepath.Join(p, "config")
	if e := os.WriteFile(target, []byte("external"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Apply(ctx, stage, plan.Digest, nil); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	expectFile(t, target, "external")
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyMissingCancellation(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j, e := s.Apply(ctx, stage, plan.Digest, func(n int, _ int64) {
		if n == 1 {
			cancel()
		}
	})
	if !errors.Is(e, context.Canceled) || j.State != "rolled_back" {
		t.Fatal(j, e)
	}
	expectAbsent(t, filepath.Join(p, "config"))
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyMissingForeignReplacementSameContent(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	target := filepath.Join(p, "config")
	j, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(target); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(target, []byte("secret config"), 0600); e != nil {
		t.Fatal(e)
	}
	j, e = s.RollbackApply(ctx, j.ID)
	if !errors.Is(e, ErrApplyRecovery) || j.State != "recovery_required" {
		t.Fatal(j, e)
	}
	expectFile(t, target, "secret config")
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyMissingForeignContent(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	target := filepath.Join(p, "config")
	j, e := s.Apply(ctx, stage, plan.Digest, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(target, []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	j, e = s.RollbackApply(ctx, j.ID)
	if !errors.Is(e, ErrApplyRecovery) || j.State != "recovery_required" {
		t.Fatal(j, e)
	}
	expectFile(t, target, "external edit")
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyMissingActualProcessExit(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	cmd := exec.Command(os.Args[0], "-test.run=^TestApplyCrashChild$")
	cmd.Env = append(os.Environ(), "RF_APPLY_CRASH_TEST=yes", "RF_APPLY_ROOT="+s.Root, "RF_APPLY_STORE="+s.Dir, "RF_APPLY_STAGE="+stage, "RF_APPLY_DIGEST="+plan.Digest)
	if out, e := cmd.CombinedOutput(); e == nil {
		t.Fatal("expected crash", string(out))
	} else if x, ok := e.(*exec.ExitError); !ok || x.ExitCode() != 73 {
		t.Fatal(e, string(out))
	}
	expectFile(t, filepath.Join(p, "config"), "secret config")
	rows, e := s.ApplyJournals()
	if e != nil || len(rows) != 1 || rows[0].State != "applying" {
		t.Fatal(rows, e)
	}
	j, e := s.RollbackApply(ctx, rows[0].ID)
	if e != nil || j.State != "rolled_back" {
		t.Fatal(j, e)
	}
	expectAbsent(t, filepath.Join(p, "config"))
	expectFile(t, filepath.Join(p, "second"), "live second")
}
func TestApplyMissingNoOverwriteAtPublish(t *testing.T) {
	s, p, stage, plan := missingFixture(t)
	ctx := context.Background()
	a := plan.Files[0]
	d, e := s.dir(false)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	id, e := randomName("apply-", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(fdPath(d), id), 0700); e != nil {
		t.Fatal(e)
	}
	dir, e := openApplyDir(d, id)
	if e != nil {
		t.Fatal(e)
	}
	defer dir.Close()
	c, e := s.prepareNew(ctx, dir, stage, 0, a)
	if e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(p, "config")
	if e = os.WriteFile(target, []byte("external"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.publishNew(ctx, dir, a, c); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	if e = s.rollbackNew(ctx, dir, a, c); !errors.Is(e, ErrApplyConflict) {
		t.Fatal(e)
	}
	expectFile(t, target, "external")
}

func TestApplyMissingExecutableRejected(t *testing.T) {
	s, p := fixture(t)
	ctx := context.Background()
	target := filepath.Join(p, "config")
	if e := os.Chmod(target, 0700); e != nil {
		t.Fatal(e)
	}
	r, e := s.CaptureEncrypted(ctx, []string{p}, testKey, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(target); e != nil {
		t.Fatal(e)
	}
	stage, e := s.RestoreStage(ctx, r.Archive.Name, testKey, r.SHA256, nil, true, nil)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := s.PreviewApply(ctx, filepath.Base(stage.Directory))
	if !errors.Is(e, ErrApplyConflict) || len(plan.Conflicts) != 1 || plan.Conflicts[0].Reason != "UNSUPPORTED_NEW_MODE" {
		t.Fatal(plan, e)
	}
	expectAbsent(t, target)
}

func TestExistingApplyPlanDigestCompatibility(t *testing.T) {
	_, _, stage, plan := missingFixture(t)
	// The old JSON form has no missing member or created identity. Serialize a
	// plan containing only an existing file in its original field order.
	plan = ApplyPlan{Stage: stage, Files: []ApplyFile{plan.Files[1]}}
	a := plan.Files[0]
	old := struct {
		Stage string `json:"stage"`
		Files []struct {
			Path      string `json:"path"`
			Before    string `json:"before"`
			After     string `json:"after"`
			OldSize   int64  `json:"old_size"`
			NewSize   int64  `json:"new_size"`
			Mode      uint32 `json:"mode"`
			UID       uint32 `json:"uid"`
			GID       uint32 `json:"gid"`
			Dev       uint64 `json:"dev"`
			Ino       uint64 `json:"ino"`
			ParentDev uint64 `json:"parent_dev"`
			ParentIno uint64 `json:"parent_ino"`
		} `json:"files"`
		Digest string `json:"digest"`
	}{Stage: stage}
	raw, e := json.Marshal(plan)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &old); e != nil {
		t.Fatal(e)
	}
	oldRaw, e := json.Marshal(old)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(raw, oldRaw) || a.Missing {
		t.Fatalf("legacy plan serialization changed: %s vs %s", raw, oldRaw)
	}
}

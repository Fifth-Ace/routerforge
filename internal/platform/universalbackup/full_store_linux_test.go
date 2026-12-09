//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

func fullFixture(t *testing.T) (Store, fb.Budget, string, []byte) {
	t.Helper()
	root := t.TempDir()
	s := Store{Root: root, Dir: filepath.Join(root, "backups")}
	if e := os.Mkdir(s.Dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "app"), []byte("data"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("app", filepath.Join(root, "alias")); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(s.Dir, "profiles.json"), []byte("[]"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(s.Dir, "backup-"+strings.Repeat("a", 32)+".rfub"), []byte("legacy"), 0600); e != nil {
		t.Fatal(e)
	}
	return s, fb.Budget{Bytes: 64 << 20, Entries: 10000, Metadata: 8 << 20}, strings.Repeat("ab", 32), []byte("hostname fixture\n")
}
func TestFullStoreExcludesVolatileEntwareTmp(t *testing.T) {
	s, b, key, native := fullFixture(t)
	tmp := filepath.Join(s.Root, "tmp")
	if e := os.Mkdir(tmp, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(tmp, "transient"), []byte("volatile"), 0600); e != nil {
		t.Fatal(e)
	}
	excludes, e := s.fullExclusions(true)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, name := range excludes {
		if name == "opt/tmp" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("volatile Entware tmp is not excluded")
	}
	mutated := false
	r, e := s.captureFullLocal(context.Background(), key, native, b, func(phase string, entries int, _ int64) {
		if phase == "capture" && entries > 0 && !mutated {
			if e := os.WriteFile(filepath.Join(tmp, "during-capture"), []byte("volatile"), 0600); e != nil {
				t.Fatal(e)
			}
			mutated = true
		}
	})
	if e != nil {
		t.Fatal(e)
	}
	if !mutated {
		t.Fatal("capture did not mutate volatile tmp fixture")
	}
	if r.Omitted != 3 {
		t.Fatalf("expected 3 omissions (backup tree + opt/tmp), got %+v", r)
	}
	if _, e = s.FullVerifyLocal(context.Background(), r.Archive.Name, key, nil); e != nil {
		t.Fatal(e)
	}
}

func TestFullStorePublishAndVerify(t *testing.T) {
	s, b, key, native := fullFixture(t)
	ctx := context.Background()
	phases := map[string]bool{}
	r, e := s.captureFullLocal(ctx, key, native, b, func(p string, _ int, _ int64) { phases[p] = true })
	if e != nil {
		t.Fatal(e)
	}
	if !r.Native || r.Omitted != 2 || r.Symlinks != 1 || r.Consistency != "live-filewise-not-snapshot" || !phases["capture"] || !phases["verify"] || !IsFullArchive(r.Archive.Name) {
		t.Fatalf("receipt %+v / %v", r, phases)
	}
	rows, e := s.FullList()
	if e != nil || len(rows) != 1 || rows[0].Name != r.Archive.Name {
		t.Fatal(rows, e)
	}
	old, e := s.List()
	if e != nil || len(old) != 1 {
		t.Fatal("legacy list changed", old, e)
	}
	v, e := s.FullVerifyLocal(ctx, r.Archive.Name, key, nil)
	if e != nil || v.FullResult != r.FullResult {
		t.Fatal(v, e)
	}
	if _, e = s.FullVerifyLocal(ctx, r.Archive.Name, strings.Repeat("cd", 32), nil); e == nil {
		t.Fatal("wrong key")
	}
	if _, e = s.Open(r.Archive.Name); e == nil {
		t.Fatal("legacy open accepted new format")
	}
	if e = s.FullDelete(r.Archive.Name); e != nil {
		t.Fatal(e)
	}
	rows, e = s.FullList()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if _, e = os.Stat(filepath.Join(s.Dir, old[0].Name)); e != nil {
		t.Fatal("legacy archive lost", e)
	}
}
func TestFullStoreCancellationAndFailure(t *testing.T) {
	s, b, key, native := fullFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, e := s.captureFullLocal(ctx, key, native, b, func(p string, n int, _ int64) {
		if p == "capture" && n > 0 {
			cancel()
		}
	})
	if e == nil {
		t.Fatal("cancelled backup accepted")
	}
	rows, e := s.FullList()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	files, e := os.ReadDir(filepath.Join(s.Dir, fullSubdir))
	if e != nil || len(files) != 0 {
		t.Fatal("partial file retained", files, e)
	}
	if _, e = s.captureFullLocal(context.Background(), key, []byte("not native"), b, nil); !errors.Is(e, ErrNativeConfig) {
		t.Fatal(e)
	}
	b.Entries = 1
	if _, e = s.captureFullLocal(context.Background(), key, native, b, nil); !errors.Is(e, fb.ErrBudget) {
		t.Fatal(e)
	}
	rows, e = s.FullList()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
}
func TestFullStoreRejectsSymlinkAndBadName(t *testing.T) {
	s, _, _, _ := fullFixture(t)
	outside := t.TempDir()
	if e := os.Symlink(outside, filepath.Join(s.Dir, fullSubdir)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.FullList(); e == nil {
		t.Fatal("symlink accepted")
	}
	if _, e := s.FullOpen("../secret"); e == nil {
		t.Fatal("traversal accepted")
	}
	if e := s.FullDelete("backup-" + strings.Repeat("a", 32) + ".rfub"); e == nil {
		t.Fatal("legacy delete accepted")
	}
}
func TestFullMemoryPolicy(t *testing.T) {
	for _, x := range []struct {
		raw  string
		want int64
	}{{"MemFree: 65536 kB\nMemAvailable: 131072 kB\n", 128 << 20}, {"MemFree: 65536 kB\n", 64 << 20}} {
		n, e := fullAvailableMemory(strings.NewReader(x.raw))
		if e != nil || n != x.want {
			t.Fatal(n, e)
		}
	}
	for _, raw := range []string{"", "MemFree: 65536 kB\nMemAvailable: 0 kB\n", "MemAvailable: -1 kB\n", "MemAvailable: 1024 kB\n"} {
		if _, e := fullAvailableMemory(strings.NewReader(raw)); !errors.Is(e, ErrFullMemory) {
			t.Fatal(raw, e)
		}
	}
}

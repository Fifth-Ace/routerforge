//go:build linux

package universalbackup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScheduleStorePrivateAndExcluded(t *testing.T) {
	s, _ := fixture(t)
	if rows, e := s.LoadSchedules(); e != nil || len(rows) != 0 {
		t.Fatal(e)
	}
	key := strings.Repeat("12", 32)
	r := Schedule{Profile: Profile{ID: "app", Name: "Application", Paths: []string{s.Root}}, Key: key, Hours: 24, Keep: 2, State: "disabled"}
	if e := s.SaveSchedules([]Schedule{r}); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(s.Dir, "schedules.json")
	st, e := os.Stat(path)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("private mode", e)
	}
	rows, e := s.LoadSchedules()
	if e != nil || len(rows) != 1 || rows[0].Key != key || rows[0].Enabled {
		t.Fatal("load", e)
	}
	if ProfileDigest(r.Profile) != ProfileDigest(rows[0].Profile) {
		t.Fatal("digest instability")
	}
	result, e := s.CaptureEncrypted(context.Background(), []string{s.Root}, key, nil)
	if e != nil {
		t.Fatal(e)
	}
	_, manifest, e := s.Inspect(context.Background(), result.Archive.Name, key)
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range manifest.Entries {
		if strings.Contains(entry.Path, "schedules.json") || strings.Contains(entry.Path, "universal-backup/") {
			t.Fatal("private store captured")
		}
	}
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = s.LoadSchedules(); e == nil {
		t.Fatal("accepted unsafe mode")
	}
	if e = s.SaveSchedules([]Schedule{r}); e == nil {
		t.Fatal("overwrote unsafe file")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	outside := filepath.Join(t.TempDir(), "target")
	if e = os.WriteFile(outside, []byte("untouched"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, path); e != nil {
		t.Fatal(e)
	}
	if _, e = s.LoadSchedules(); e == nil {
		t.Fatal("accepted symlink")
	}
	if e = s.SaveSchedules([]Schedule{r}); e == nil {
		t.Fatal("overwrote symlink")
	}
	b, e := os.ReadFile(outside)
	if e != nil || string(b) != "untouched" {
		t.Fatal("external write", e)
	}
}
func TestScheduleStoreRejectsInvalidRules(t *testing.T) {
	s, p := fixture(t)
	base := Schedule{Profile: Profile{ID: "app", Name: "App", Paths: []string{p}}, Key: strings.Repeat("ab", 32), Hours: 24, Keep: 1, State: "disabled"}
	for _, mutate := range []func(*Schedule){
		func(r *Schedule) { r.Key = "bad" }, func(r *Schedule) { r.Hours = 0 }, func(r *Schedule) { r.Keep = 4 }, func(r *Schedule) { r.MountID = "bad" }, func(r *Schedule) { r.State = "arbitrary" }, func(r *Schedule) { r.Enabled = true }, func(r *Schedule) { r.State = "running" }, func(r *Schedule) { r.Profile.Paths = []string{"/etc"} }, func(r *Schedule) {
			r.History = []ScheduleRun{{At: time.Now(), State: "verified", Archive: "../secret"}}
		},
	} {
		r := base
		mutate(&r)
		if s.SaveSchedules([]Schedule{r}) == nil {
			t.Fatal("accepted invalid rule")
		}
	}
	if s.SaveSchedules([]Schedule{base, base}) == nil {
		t.Fatal("duplicate profile")
	}
	if e := s.SaveSchedules([]Schedule{base}); e != nil {
		t.Fatal(e)
	}
}

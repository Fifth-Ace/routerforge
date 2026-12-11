//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func scheduleFixture(t *testing.T) (*universalBackupService, ub.Profile, string) {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, "app")
	if e := os.Mkdir(p, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "config"), []byte("config"), 0600); e != nil {
		t.Fatal(e)
	}
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}}
	profile := ub.Profile{ID: "custom-app", Name: "Custom App", Paths: []string{p}}
	if e := s.store.SaveProfile(profile, false); e != nil {
		t.Fatal(e)
	}
	return s, profile, strings.Repeat("cd", 32)
}
func scheduleRead(t *testing.T, s *universalBackupService) []ub.Schedule {
	t.Helper()
	rows, e := s.store.LoadSchedules()
	if e != nil {
		t.Fatal(e)
	}
	return rows
}
func scheduleWait(t *testing.T, s *universalBackupService) universalBackupJob {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		s.mu.Lock()
		busy := s.cancel != nil
		j := s.job
		s.mu.Unlock()
		if !busy {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("schedule timeout")
	return universalBackupJob{}
}
func allowScheduleLease() (func(), error) { return func() {}, nil }
func TestScheduledBackupHTTPAndRotation(t *testing.T) {
	s, p, key := scheduleFixture(t)
	mux := http.NewServeMux()
	s.register(mux)
	call := func(method, path string, q any, auth bool) *httptest.ResponseRecorder {
		b, _ := json.Marshal(q)
		r := httptest.NewRequest(method, universalBackupAPI+path, strings.NewReader(string(b)))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), key) {
			t.Fatal("secret in response")
		}
		return w
	}
	create := scheduleRequest{Confirm: "STORE_KEY_AND_SCHEDULE_BACKUP", Operation: "create", ProfileID: p.ID, ProfileDigest: ub.ProfileDigest(p), Key: key, Hours: 1, Keep: 1}
	if w := call("GET", "/schedules", nil, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/schedule", create, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	stale := create
	stale.ProfileDigest = strings.Repeat("0", 64)
	if w := call("POST", "/schedule", stale, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/schedules", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), create.ProfileDigest) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", "/schedule", create, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	rows := scheduleRead(t, s)
	if rows[0].Enabled || rows[0].State != "disabled" {
		t.Fatal("enabled by creation")
	}
	calendar := &ub.CalendarSchedule{Mode: "daily", Time: "04:15", Zone: "Europe/Moscow"}
	edit := scheduleRequest{Confirm: "EDIT_BACKUP_SCHEDULE", Operation: "edit", ProfileID: p.ID, Calendar: calendar}
	if w := call("POST", "/schedule", edit, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/schedule", edit, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if rule := scheduleRead(t, s)[0]; rule.Enabled || rule.Key != key || rule.Calendar == nil || *rule.Calendar != *calendar {
		t.Fatal("editing time changed independent rule fields")
	}
	edit.Calendar = nil
	edit.Hours = 1
	if w := call("POST", "/schedule", edit, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	enable := scheduleRequest{Confirm: "ENABLE_BACKUP_SCHEDULE", Operation: "enable", ProfileID: p.ID}
	if w := call("POST", "/schedule", enable, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	rows = scheduleRead(t, s)
	due := rows[0].Next
	// Preserve the approved profile even when the ordinary profile changes later.
	edited := p
	edited.Paths = []string{s.store.Root}
	if e := s.store.SaveProfile(edited, false); e != nil {
		t.Fatal(e)
	}
	if rows[0].Profile.Paths[0] != p.Paths[0] {
		t.Fatal("scope changed")
	}
	s.scheduleTick(due.Add(-time.Second), func() (func(), error) { t.Fatal("early execution"); return nil, nil })
	s.scheduleTick(due, func() (func(), error) { return nil, errors.New("lease busy") })
	if rows = scheduleRead(t, s); rows[0].State != "scheduled" {
		t.Fatal("lease failure changed rule")
	}
	manual, e := s.store.CaptureEncrypted(context.Background(), p.Paths, key, nil)
	if e != nil {
		t.Fatal(e)
	}
	s.scheduleTick(due, allowScheduleLease)
	if j := scheduleWait(t, s); j.State != "verified" {
		t.Fatal(j)
	}
	rows = scheduleRead(t, s)
	first := rows[0].Archives[0]
	if len(rows[0].History) != 1 || !rows[0].Enabled {
		t.Fatal("first result")
	}
	s.scheduleTick(rows[0].Next, allowScheduleLease)
	if j := scheduleWait(t, s); j.State != "verified" {
		t.Fatal(j)
	}
	rows = scheduleRead(t, s)
	if len(rows[0].Archives) != 1 || rows[0].Archives[0].Name == first.Name || len(rows[0].History) != 2 {
		t.Fatal("rotation ledger")
	}
	if _, e = s.store.Open(first.Name); !os.IsNotExist(e) {
		t.Fatal("old archive retained", e)
	}
	f, e := s.store.Open(manual.Archive.Name)
	if e != nil {
		t.Fatal("manual archive lost", e)
	}
	f.Close()
	if w := call("GET", "/schedules", nil, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/schedule", scheduleRequest{Confirm: "DISABLE_BACKUP_SCHEDULE", Operation: "disable", ProfileID: p.ID}, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	s.scheduleTick(rows[0].Next, func() (func(), error) { t.Fatal("disabled rule ran"); return nil, nil })
	if w := call("POST", "/schedule", scheduleRequest{Confirm: "DELETE_BACKUP_SCHEDULE", Operation: "delete", ProfileID: p.ID}, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if len(scheduleRead(t, s)) != 0 {
		t.Fatal("delete failed")
	}
	archives, e := s.store.List()
	if e != nil || len(archives) != 2 {
		t.Fatal("delete removed archive", e, len(archives))
	}
}
func TestScheduleFailureRetainsPriorCopies(t *testing.T) {
	for _, mode := range []string{"partial", "export-failure", "changed-old", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, p, key := scheduleFixture(t)
			now := time.Now().UTC()
			r := ub.Schedule{Profile: p, Key: key, Hours: 1, Keep: 1, Enabled: true, Next: now, State: "scheduled"}
			if mode == "export-failure" {
				r.MountID = strings.Repeat("a", 64)
				s.scheduleExport = func(ctx context.Context, q universalBackupRequest) (ub.Result, error) {
					if q.Key != key || q.MountID != r.MountID {
						t.Error("bad export request")
					}
					return s.store.VerifyKey(ctx, q.Name, q.Key)
				}
			}
			if e := s.store.SaveSchedules([]ub.Schedule{r}); e != nil {
				t.Fatal(e)
			}
			s.scheduleTick(now, allowScheduleLease)
			if j := scheduleWait(t, s); j.State != "verified" {
				t.Fatal(j)
			}
			rows := scheduleRead(t, s)
			old := rows[0].Archives[0].Name
			switch mode {
			case "partial":
				if e := os.Symlink("missing", filepath.Join(p.Paths[0], "link")); e != nil {
					t.Fatal(e)
				}
			case "export-failure":
				s.scheduleExport = func(context.Context, universalBackupRequest) (ub.Result, error) {
					return ub.Result{}, errors.New("failed destination")
				}
			case "changed-old":
				if e := os.WriteFile(filepath.Join(s.store.Dir, old), []byte("damaged"), 0600); e != nil {
					t.Fatal(e)
				}
			case "cancelled":
				rows[0].MountID = strings.Repeat("b", 64)
				s.scheduleExport = func(ctx context.Context, q universalBackupRequest) (ub.Result, error) {
					s.mu.Lock()
					s.cancel()
					s.mu.Unlock()
					return ub.Result{}, ctx.Err()
				}
				if e := s.store.SaveSchedules(rows); e != nil {
					t.Fatal(e)
				}
			}
			s.scheduleTick(rows[0].Next, allowScheduleLease)
			j := scheduleWait(t, s)
			if j.State != "failed" && j.State != "verified_partial" {
				t.Fatal(j)
			}
			rows = scheduleRead(t, s)
			if rows[0].Enabled || len(rows[0].Archives) != 2 || len(rows[0].History) != 2 {
				t.Fatal("failed rule not safely stopped")
			}
			f, e := s.store.Open(old)
			if e != nil {
				t.Fatal("old archive deleted", e)
			}
			f.Close()
		})
	}
}
func TestScheduleInterruptedReservationNeverReplays(t *testing.T) {
	s, p, key := scheduleFixture(t)
	now := time.Now().UTC()
	r := ub.Schedule{Profile: p, Key: key, Hours: 1, Keep: 1, Enabled: true, Next: now.Add(-time.Hour), Last: now.Add(-2 * time.Hour), State: "running"}
	if e := s.store.SaveSchedules([]ub.Schedule{r}); e != nil {
		t.Fatal(e)
	}
	resumed := &universalBackupService{store: s.store}
	resumed.scheduleTick(now, func() (func(), error) { t.Fatal("interrupted rule replayed"); return nil, nil })
	rows := scheduleRead(t, resumed)
	if rows[0].Enabled || rows[0].State != "interrupted" || len(rows[0].History) != 1 || rows[0].History[0].State != "interrupted" {
		t.Fatal("interrupted state not durable")
	}
}
func TestLegacyScheduleCapturesOnlyEntware(t *testing.T) {
	s, p, key := scheduleFixture(t)
	now := time.Now().UTC()
	s.nativeRead = func(context.Context) ([]byte, error) {
		t.Error("scheduled capture queried KeeneticOS")
		return nil, ub.ErrNativeConfig
	}
	r := ub.Schedule{Profile: p, Key: key, Hours: 1, Keep: 1, Enabled: true, Next: now, State: "scheduled", NativeConfig: true}
	if e := s.store.SaveSchedules([]ub.Schedule{r}); e != nil {
		t.Fatal(e)
	}
	s.scheduleTick(now, allowScheduleLease)
	j := scheduleWait(t, s)
	if j.State != "verified" {
		t.Fatal(j)
	}
	_, m, e := s.store.Inspect(context.Background(), j.Result.Archive.Name, key)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, v := range m.Entries {
		if v.Path == "keeneticos/running-config.txt" {
			found = true
		}
	}
	if found {
		t.Fatal("scheduled capture included KeeneticOS")
	}
}

func TestScheduleRunNowHTTP(t *testing.T) {
	s, p, key := scheduleFixture(t)
	leaseDenied := false
	acquire := func() (func(), error) {
		if leaseDenied {
			return nil, errors.New("lease busy")
		}
		return allowScheduleLease()
	}
	handler := mutationOnly(func(w http.ResponseWriter, r *http.Request) { s.scheduleActionWithLease(w, r, acquire) })
	call := func(q scheduleRequest, auth bool, code int) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", universalBackupAPI+"/schedule", strings.NewReader(string(b)))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != code || strings.Contains(w.Body.String(), key) {
			t.Fatalf("unexpected HTTP %d: %s", w.Code, w.Body.String())
		}
		return w
	}
	create := scheduleRequest{Confirm: "STORE_KEY_AND_SCHEDULE_BACKUP", Operation: "create", ProfileID: p.ID, ProfileDigest: ub.ProfileDigest(p), Key: key, Hours: 1, Keep: 1}
	run := scheduleRequest{Confirm: "RUN_BACKUP_SCHEDULE_NOW", Operation: "run-now", ProfileID: p.ID}
	call(create, true, 200)
	call(run, false, 403)
	call(run, true, 409)
	call(scheduleRequest{Confirm: "ENABLE_BACKUP_SCHEDULE", Operation: "enable", ProfileID: p.ID}, true, 200)
	before := scheduleRead(t, s)[0]
	bad := run
	bad.Confirm = "wrong"
	call(bad, true, 400)
	bad = run
	bad.Hours = 1
	call(bad, true, 400)
	bad = run
	bad.Key = key
	call(bad, true, 400)
	leaseDenied = true
	call(run, true, 409)
	leaseDenied = false
	s.mu.Lock()
	_, s.cancel = context.WithCancel(context.Background())
	s.mu.Unlock()
	call(run, true, 409)
	s.mu.Lock()
	s.cancel()
	s.cancel = nil
	s.mu.Unlock()
	after := scheduleRead(t, s)[0]
	if after.State != before.State || !after.Next.Equal(before.Next) || len(after.History) != 0 {
		t.Fatal("rejected run mutated schedule")
	}
	manual, e := s.store.CaptureEncrypted(context.Background(), p.Paths, key, nil)
	if e != nil {
		t.Fatal(e)
	}
	var first, prevID string
	for i := 0; i < 2; i++ {
		start := time.Now().UTC()
		w := call(run, true, 202)
		var receipt universalBackupJob
		if e = json.Unmarshal(w.Body.Bytes(), &receipt); e != nil || len(receipt.ID) != 32 || receipt.ID == prevID || receipt.Kind != "scheduled-capture" || receipt.State != "running" {
			t.Fatal("invalid receipt", receipt, e)
		}
		prevID = receipt.ID
		j := scheduleWait(t, s)
		if j.ID != receipt.ID || j.State != "verified" || j.Result == nil {
			t.Fatal(j)
		}
		row := scheduleRead(t, s)[0]
		if !row.Enabled || row.Hours != 1 || row.Keep != 1 || len(row.History) != i+1 || len(row.Archives) != 1 || row.Last.Before(start) || !row.Next.Equal(row.Last.Add(time.Hour)) || row.Archives[0].Name != j.Result.Archive.Name || row.Archives[0].SHA256 != j.Result.SHA256 {
			t.Fatal("wrong schedule outcome")
		}
		if i == 0 {
			first = row.Archives[0].Name
		} else if first == row.Archives[0].Name {
			t.Fatal("no replacement")
		}
	}
	if f, e := s.store.Open(first); !os.IsNotExist(e) {
		if f != nil {
			f.Close()
		}
		t.Fatal("first copy retained", e)
	}
	f, e := s.store.Open(manual.Archive.Name)
	if e != nil {
		t.Fatal("manual archive lost", e)
	}
	f.Close()
	call(scheduleRequest{Confirm: "DISABLE_BACKUP_SCHEDULE", Operation: "disable", ProfileID: p.ID}, true, 200)
	call(run, true, 409)
}

func TestLocalFullScheduleRetainsOnlyOwnedArchives(t *testing.T) {
	s, _, _ := scheduleFixture(t)
	mux := http.NewServeMux()
	s.register(mux)
	call := func(q scheduleRequest) *httptest.ResponseRecorder {
		data, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, universalBackupAPI+"/schedule", strings.NewReader(string(data)))
		request.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		return response
	}
	create := scheduleRequest{Operation: "create", Confirm: "STORE_KEY_AND_SCHEDULE_BACKUP",
		Name: "Local Full", Full: &ub.FullSchedule{Compression: "fast"}, Hours: 2, Keep: 1, EnableNow: true}
	if w := call(create); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	manual, err := s.store.FullCaptureRFF(context.Background(), "", nil, ub.RFFOptions{Profile: "fast"})
	if err != nil {
		t.Fatal(err)
	}
	first := scheduleRead(t, s)[0]
	s.scheduleTick(first.Next, allowScheduleLease)
	if job := scheduleWait(t, s); job.State != "verified" || job.Full == nil || job.Full.Format.Encrypted {
		t.Fatalf("first scheduled full backup: %+v", job)
	}
	second := scheduleRead(t, s)[0]
	if len(second.Archives) != 1 {
		t.Fatal("missing ownership record")
	}
	s.scheduleTick(second.Next, allowScheduleLease)
	if job := scheduleWait(t, s); job.State != "verified" {
		t.Fatalf("second scheduled full backup: %+v", job)
	}
	last := scheduleRead(t, s)[0]
	if len(last.Archives) != 1 || last.Archives[0].Name == second.Archives[0].Name {
		t.Fatal("scheduled retention did not replace the first archive")
	}
	if _, err := s.store.FullVerifyLocal(context.Background(), manual.Archive.Name, "", nil); err != nil {
		t.Fatalf("manual archive was modified: %v", err)
	}
	if f, err := s.store.FullOpen(second.Archives[0].Name); !os.IsNotExist(err) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("retired archive is still present or cannot be proven removed: %v", err)
	}
}

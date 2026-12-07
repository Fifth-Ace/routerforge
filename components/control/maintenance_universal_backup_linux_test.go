//go:build linux

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func TestUniversalBackupHTTP(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	source := filepath.Join(root, "config")
	if e := os.WriteFile(source, []byte("secret"), 0600); e != nil {
		t.Fatal(e)
	}
	s := &universalBackupService{store: ub.Store{Root: root, Dir: store}}
	mux := http.NewServeMux()
	s.register(mux)
	request := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, universalBackupAPI+path, strings.NewReader(body))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/mounts", "/status", "/discover", "/package?name=x", "/download?name=x"} {
		if w := request("GET", path, "", false); w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
	if w := request("POST", "/capture", `{"confirm":"BACKUP_PLAINTEXT_LOCAL"}`, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/capture", `{"confirm":"no"}`, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/capture", "", true); w.Code != 405 {
		t.Fatal(w.Code)
	}
	raw, _ := json.Marshal(universalBackupRequest{Confirm: "BACKUP_PLAINTEXT_LOCAL", Paths: []string{source}})
	w := request("POST", "/capture", string(raw), true)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	var status struct {
		Job  universalBackupJob `json:"job"`
		Busy bool               `json:"busy"`
	}
	for {
		w = request("GET", "/status", "", true)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if !status.Busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.Job.State != "verified" || status.Job.Result == nil {
		t.Fatal(status.Job)
	}
	name := status.Job.Result.Archive.Name
	w = request("GET", "/download?name="+name, "", true)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/gzip" || !strings.Contains(w.Header().Get("Content-Disposition"), name) {
		t.Fatal(w.Code, w.Header())
	}
	if w = request("GET", "/download?name=../config", "", true); w.Code != 404 {
		t.Fatal(w.Code)
	}
	key := strings.Repeat("ab", 32)
	for _, body := range []string{`{"confirm":"BACKUP_ENCRYPTED_LOCAL","paths":["/opt/etc"]}`, `{"confirm":"BACKUP_PLAINTEXT_LOCAL","key":"` + key + `"}`, `{"confirm":"EXPORT_ENCRYPTED_BACKUP","name":"` + name + `","key":"` + key + `","mount_id":"` + strings.Repeat("a", 64) + `"}`} {
		route := "/capture"
		if strings.Contains(body, "EXPORT_ENCRYPTED_BACKUP") {
			route = "/export"
		}
		if w = request("POST", route, body, true); w.Code != 400 || strings.Contains(w.Body.String(), key) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	raw, _ = json.Marshal(universalBackupRequest{Confirm: "BACKUP_ENCRYPTED_LOCAL", Paths: []string{source}, Key: key})
	if w = request("POST", "/capture", string(raw), true); w.Code != 202 || strings.Contains(w.Body.String(), key) {
		t.Fatal(w.Code, w.Body.String())
	}
	waitJob := func() universalBackupJob {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			w = request("GET", "/status", "", true)
			if w.Code != 200 || strings.Contains(w.Body.String(), key) || json.Unmarshal(w.Body.Bytes(), &status) != nil {
				t.Fatal(w.Code, w.Body.String())
			}
			if !status.Busy {
				return status.Job
			}
			if time.Now().After(deadline) {
				t.Fatal("job timeout")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	job := waitJob()
	if job.State != "verified" || job.Result == nil || !ub.Encrypted(job.Result.Archive.Name) {
		t.Fatal(job)
	}
	encryptedName := job.Result.Archive.Name
	if w = request("GET", "/download?name="+encryptedName, "", true); w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Body.String(), "RFUB-ENC-1\n") {
		t.Fatal(w.Code, w.Header())
	}
	raw, _ = json.Marshal(universalBackupRequest{Confirm: "VERIFY_BACKUP", Name: encryptedName, Key: strings.Repeat("a", 64)})
	if w = request("POST", "/verify", string(raw), true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	if job = waitJob(); job.State != "failed" || job.Error != "BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE" {
		t.Fatal(job)
	}
	raw, _ = json.Marshal(universalBackupRequest{Confirm: "VERIFY_BACKUP", Name: encryptedName, Key: key})
	if w = request("POST", "/verify", string(raw), true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	if job = waitJob(); job.State != "verified" || job.Result == nil {
		t.Fatal(job)
	}

	for _, route := range []string{"/import", "/inspect", "/restore-stage"} {
		if w = request("POST", route, "{}", false); w.Code != 403 {
			t.Fatal(route, w.Code)
		}
	}
	if w = request("GET", "/preview?id=x&offset=0", "", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	raw, _ = json.Marshal(universalBackupRequest{Confirm: "INSPECT_BACKUP", Name: encryptedName, Key: key})
	if w = request("POST", "/inspect", string(raw), true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = waitJob()
	if job.State != "verified" || job.Result == nil {
		t.Fatal(job)
	}
	if w = request("GET", "/preview?id="+job.ID+"&offset=0", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "opt/config") || strings.Contains(w.Body.String(), key) {
		t.Fatal(w.Code, w.Body.String())
	}
	if job.Migration == nil || job.Migration.SourceInventory != "absent" {
		t.Fatal(job.Migration)
	}
	if w = request("GET", "/migration?id="+job.ID+"&offset=0", "", false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = request("GET", "/migration?id="+job.ID+"&offset=0", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"total":0`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request("GET", "/migration?id=wrong&offset=0", "", true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w = request("GET", "/migration?id="+job.ID+"&offset=-1", "", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w = request("GET", "/preview?id=wrong&offset=0", "", true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	restore := universalBackupRequest{Confirm: "RESTORE_TO_PRIVATE_DIRECTORY", ID: job.ID, Name: encryptedName, Digest: job.Result.SHA256, Key: key, Paths: []string{"opt/config"}}
	bad := restore
	bad.Digest = strings.Repeat("a", 64)
	raw, _ = json.Marshal(bad)
	if w = request("POST", "/restore-stage", string(raw), true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	raw, _ = json.Marshal(restore)
	if w = request("POST", "/restore-stage", string(raw), true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = waitJob()
	if job.State != "staged" || job.Recovery == nil {
		t.Fatal(job)
	}
	recovered, e := os.ReadFile(filepath.Join(job.Recovery.Directory, "opt/config"))
	if e != nil || string(recovered) != "secret" {
		t.Fatal(string(recovered), e)
	}
	if w = request("GET", "/preview?id="+restore.ID+"&offset=0", "", true); w.Code != 409 {
		t.Fatal(w.Code)
	}

}

func TestUniversalApplyHTTP(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "store")
	app := filepath.Join(root, "etc", "generic-app")
	if e := os.MkdirAll(app, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(app, "settings.json")
	if e := os.WriteFile(file, []byte("archive data"), 0600); e != nil {
		t.Fatal(e)
	}
	s := &universalBackupService{store: ub.Store{Root: root, Dir: dir}}
	ctx := context.Background()
	r, e := s.store.Capture(ctx, []string{file}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file, []byte("live data"), 0600); e != nil {
		t.Fatal(e)
	}
	stage, e := s.store.RestoreStage(ctx, r.Archive.Name, "", r.SHA256, nil, true, nil)
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	s.register(mux)
	call := func(method, route string, q any, auth bool) *httptest.ResponseRecorder {
		var raw []byte
		if q != nil {
			raw, _ = json.Marshal(q)
		}
		req := httptest.NewRequest(method, universalBackupAPI+route, strings.NewReader(string(raw)))
		if auth {
			req.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	wait := func() universalBackupJob {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			w := call("GET", "/status", nil, true)
			var status struct {
				Job  universalBackupJob `json:"job"`
				Busy bool               `json:"busy"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil {
				t.Fatal(w.Code, w.Body.String())
			}
			if !status.Busy {
				return status.Job
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timeout")
		return universalBackupJob{}
	}
	for _, route := range []string{"/apply-preview", "/apply", "/apply-prepare-dirs", "/apply-rollback", "/apply-forget"} {
		if w := call("POST", route, map[string]string{}, false); w.Code != 403 {
			t.Fatal(route, w.Code)
		}
	}
	if w := call("POST", "/apply", universalBackupRequest{Confirm: "APPLY_QUIESCENT_FILES", Name: filepath.Base(stage.Directory)}, true); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", "/apply-preview", universalBackupRequest{Confirm: "PREVIEW_LIVE_RESTORE", Name: filepath.Base(stage.Directory)}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job := wait()
	if job.State != "planned" || job.ApplyPlan == nil || len(job.ApplyPlan.Files) != 1 {
		t.Fatal(job)
	}
	q := universalBackupRequest{Confirm: "APPLY_QUIESCENT_FILES", Name: job.ApplyPlan.Stage, ID: job.ID, Digest: job.ApplyPlan.Digest}
	bad := q
	bad.Digest = strings.Repeat("a", 64)
	if w := call("POST", "/apply", bad, true); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", "/apply", q, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "committed" || job.ApplyReceipt == nil {
		t.Fatal(job)
	}
	b, e := os.ReadFile(file)
	if e != nil || string(b) != "archive data" {
		t.Fatal(string(b), e)
	}
	id := job.ApplyReceipt.ID
	if w := call("POST", "/apply-rollback", universalBackupRequest{Confirm: "ROLLBACK_QUIESCENT_FILES", Name: id}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "rolled_back" {
		t.Fatal(job)
	}
	b, e = os.ReadFile(file)
	if e != nil || string(b) != "live data" {
		t.Fatal(string(b), e)
	}
	if w := call("POST", "/apply-forget", universalBackupRequest{Confirm: "FORGET_RESTORE_SAFETY_COPY", Name: id}, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if e = os.Chmod(file, 0700); e != nil {
		t.Fatal(e)
	}
	if w := call("POST", "/apply-preview", universalBackupRequest{Confirm: "PREVIEW_LIVE_RESTORE", Name: filepath.Base(stage.Directory)}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "blocked" || job.ApplyPlan == nil || len(job.ApplyPlan.Conflicts) != 1 || job.ApplyPlan.Digest != "" {
		t.Fatal(job)
	}

	// Missing regular files in an existing safe parent are now explicitly planned.
	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if w := call("POST", "/apply-preview", universalBackupRequest{Confirm: "PREVIEW_LIVE_RESTORE", Name: filepath.Base(stage.Directory)}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "planned" || job.ApplyPlan == nil || len(job.ApplyPlan.Files) != 1 || !job.ApplyPlan.Files[0].Missing {
		t.Fatal(job)
	}
	if w := call("POST", "/apply", universalBackupRequest{Confirm: "APPLY_QUIESCENT_FILES", Name: job.ApplyPlan.Stage, ID: job.ID, Digest: job.ApplyPlan.Digest}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "committed" || job.ApplyReceipt == nil {
		t.Fatal(job)
	}
	b, e = os.ReadFile(file)
	if e != nil || string(b) != "archive data" {
		t.Fatal(string(b), e)
	}
	if w := call("POST", "/apply-rollback", universalBackupRequest{Confirm: "ROLLBACK_QUIESCENT_FILES", Name: job.ApplyReceipt.ID}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "rolled_back" {
		t.Fatal(job)
	}
	if _, e = os.Lstat(file); !os.IsNotExist(e) {
		t.Fatal(e)
	}

	if e = os.Remove(app); e != nil {
		t.Fatal(e)
	}
	if w := call("POST", "/apply-prepare-dirs", universalBackupRequest{Confirm: "PREPARE_QUIESCENT_DIRECTORIES", Name: filepath.Base(stage.Directory)}, true); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", "/apply-preview", universalBackupRequest{Confirm: "PREVIEW_LIVE_RESTORE", Name: filepath.Base(stage.Directory)}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "directories_required" || job.ApplyPlan == nil || len(job.ApplyPlan.Directories) != 1 || job.ApplyPlan.Digest == "" {
		t.Fatal(job)
	}
	q = universalBackupRequest{Confirm: "PREPARE_QUIESCENT_DIRECTORIES", Name: job.ApplyPlan.Stage, ID: job.ID, Digest: job.ApplyPlan.Digest}
	bad = q
	bad.Digest = strings.Repeat("a", 64)
	if w := call("POST", "/apply-prepare-dirs", bad, true); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, e = os.Stat(app); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if w := call("POST", "/apply-prepare-dirs", q, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "directories_prepared" || job.DirectoryPreparation == nil || len(job.DirectoryPreparation.Created) != 1 {
		t.Fatal(job)
	}
	if st, e := os.Stat(app); e != nil || st.Mode().Perm() != 0700 {
		t.Fatal(st, e)
	}
	if _, e = os.Stat(file); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if w := call("POST", "/apply-preview", universalBackupRequest{Confirm: "PREVIEW_LIVE_RESTORE", Name: filepath.Base(stage.Directory)}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "planned" || job.ApplyPlan == nil || len(job.ApplyPlan.Files) != 1 || !job.ApplyPlan.Files[0].Missing {
		t.Fatal(job)
	}
	if w := call("POST", "/apply", universalBackupRequest{Confirm: "APPLY_QUIESCENT_FILES", Name: job.ApplyPlan.Stage, ID: job.ID, Digest: job.ApplyPlan.Digest}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.State != "committed" {
		t.Fatal(job)
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != "archive data" {
		t.Fatal(string(b), e)
	}
}

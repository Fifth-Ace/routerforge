//go:build linux

package main

import (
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

}

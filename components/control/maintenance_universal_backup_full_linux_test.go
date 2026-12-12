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

func TestUniversalFullBackupHTTP(t *testing.T) {
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "app"), []byte("data"), 0600); e != nil {
		t.Fatal(e)
	}
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}, nativeRead: func(context.Context) ([]byte, error) {
		t.Error("RFF capture queried KeeneticOS")
		return nil, ub.ErrNativeConfig
	}}
	mux := http.NewServeMux()
	s.register(mux)
	key := strings.Repeat("ab", 32)
	request := func(method, path, body string, auth bool, rng string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, universalBackupAPI+path, strings.NewReader(body))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	prepare := `{"confirm":"PREPARE_CURRENT_RESTORE","name":"full-` + strings.Repeat("b", 32) + `.rff","digest":"` + key + `"}`
	if w := request("POST", "/full-current-prepare", prepare, false, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/full-current-prepare", prepare, true, ""); w.Code != 409 || !strings.Contains(w.Body.String(), "BACKUP_FULL_PREVIEW_REQUIRED") {
		t.Fatal(w.Code, w.Body)
	}
	if w := request("POST", "/full-current-discard", `{"confirm":"DISCARD_CURRENT_RESTORE"}`, false, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}

	body := `{"confirm":"CAPTURE_LIVE_ENTWARE","key":"` + key + `"}`
	if w := request("POST", "/full-capture", body, false, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/full-capture", "", true, ""); w.Code != 405 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/full-capture", `{"confirm":"CAPTURE_LIVE_ENTWARE"}`, true, ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/full-capture", body, true, ""); w.Code != 202 || strings.Contains(w.Body.String(), key) {
		t.Fatal(w.Code)
	}
	wait := func() universalBackupJob {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			w := request("GET", "/status", "", true, "")
			var state struct {
				Job  universalBackupJob `json:"job"`
				Busy bool               `json:"busy"`
			}
			if w.Code != 200 || strings.Contains(w.Body.String(), key) || json.Unmarshal(w.Body.Bytes(), &state) != nil {
				t.Fatal(w.Code)
			}
			if !state.Busy {
				return state.Job
			}
			if time.Now().After(deadline) {
				t.Fatal("timeout")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	job := wait()
	if job.State != "full_verified" || job.Full == nil || job.Result != nil || job.Full.Native || job.Full.Consistency != "live-filewise-not-snapshot" {
		t.Fatal(job)
	}
	name := job.Full.Archive.Name
	if w := request("GET", "/download?name="+name, "", false, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := request("GET", "/download?name="+name, "", true, "bytes=0-10")
	if w.Code != 206 || w.Body.Len() != 11 || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal(w.Code, w.Header())
	}
	if w = request("POST", "/inspect", `{"confirm":"INSPECT_BACKUP","name":"`+name+`","key":"`+key+`"}`, true, ""); w.Code != 400 {
		t.Fatal("legacy inspect accepted", w.Code)
	}
	if w = request("POST", "/full-verify", `{"confirm":"VERIFY_FULL_BACKUP","name":"`+name+`","key":"`+key+`"}`, true, ""); w.Code != 202 {
		t.Fatal(w.Code)
	}
	if verify := wait(); verify.State != "full_verified" || verify.Full == nil || verify.Full.SHA256 != job.Full.SHA256 {
		t.Fatal(verify)
	}
	if w = request("POST", "/full-delete", `{"confirm":"DELETE_FULL_BACKUP","name":"`+name+`"}`, true, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w = request("GET", "/download?name="+name, "", true, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestUniversalFullBackupHTTPReportsCaptureDiagnostics(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if e := os.WriteFile(outside, []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(outside, filepath.Join(root, "app")); e != nil {
		t.Fatal(e)
	}
	storeDir := filepath.Join(root, "store")
	if e := os.Mkdir(storeDir, 0700); e != nil {
		t.Fatal(e)
	}
	s := &universalBackupService{
		store:      ub.Store{Root: root, Dir: storeDir},
		nativeRead: func(context.Context) ([]byte, error) { return []byte("hostname fixture\n"), nil },
	}
	mux := http.NewServeMux()
	s.register(mux)
	key := strings.Repeat("cd", 32)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, universalBackupAPI+path, strings.NewReader(body))
		r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	body := `{"confirm":"CAPTURE_LIVE_ENTWARE","key":"` + key + `"}`
	if w := request("POST", "/full-capture", body); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	var job universalBackupJob
	for {
		w := request("GET", "/status", "")
		var state struct {
			Job  universalBackupJob `json:"job"`
			Busy bool               `json:"busy"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if !state.Busy {
			job = state.Job
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout waiting for failed capture")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if job.State != "failed" || job.Error != "FULL_BACKUP_INVALID_OR_CHANGED" {
		t.Fatal(job)
	}
	for _, want := range []string{"phase=capture", "hardlink scope", `path="opt/app"`, "nlink=2"} {
		if !strings.Contains(job.ErrorDetail, want) {
			t.Fatalf("missing %q in error detail: %q", want, job.ErrorDetail)
		}
	}
	if strings.Contains(job.ErrorDetail, key) {
		t.Fatal("recovery key leaked into error detail")
	}
}

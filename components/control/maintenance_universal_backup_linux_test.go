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
	for _, path := range []string{"/status", "/discover", "/package?name=x", "/download?name=x"} {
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
}

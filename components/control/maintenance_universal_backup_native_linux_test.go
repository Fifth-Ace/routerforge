//go:build linux

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func TestNativeConfigBufferBound(t *testing.T) {
	b := nativeConfigBuffer{data: make([]byte, 0, 4)}
	if n, e := b.Write([]byte("1234")); n != 4 || e != nil {
		t.Fatal(n, e)
	}
	if n, e := b.Write([]byte("5")); n != 0 || e == nil || !b.overflow || string(b.data) != "1234" {
		t.Fatal(n, e, b.overflow)
	}
}
func TestNativeBackupHTTP(t *testing.T) {
	root := t.TempDir()
	key := strings.Repeat("ab", 32)
	secret := "native-secret-unique"
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}, nativeRead: func(context.Context) ([]byte, error) {
		return []byte("hostname Test\n!\n description " + secret + "\n"), nil
	}}
	mux := http.NewServeMux()
	s.register(mux)
	call := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, universalBackupAPI+path, strings.NewReader(body))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), key) {
			t.Fatal("secret leak")
		}
		return w
	}
	q := `{"confirm":"BACKUP_ENCRYPTED_LOCAL","native_config":true,"key":"` + key + `"}`
	if w := call("POST", "/capture", q, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, bad := range []string{`{"confirm":"BACKUP_PLAINTEXT_LOCAL","native_config":true}`, `{"confirm":"BACKUP_ENCRYPTED_LOCAL","native_config":true}`, `{"confirm":"VERIFY_BACKUP","native_config":true}`} {
		route := "/capture"
		if strings.Contains(bad, "VERIFY_BACKUP") {
			route = "/verify"
		}
		if w := call("POST", route, bad, true); w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := call("POST", "/capture", q, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	for end := time.Now().Add(5 * time.Second); ; {
		var r struct {
			Job  universalBackupJob
			Busy bool
		}
		w := call("GET", "/status", "", true)
		if json.Unmarshal(w.Body.Bytes(), &r) != nil {
			t.Fatal(w.Code)
		}
		if !r.Busy {
			if r.Job.State != "verified" || r.Job.Result == nil || !ub.Encrypted(r.Job.Result.Archive.Name) {
				t.Fatal(r.Job)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

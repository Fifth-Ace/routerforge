//go:build linux

package main

import (
	"bytes"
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

func TestNativeConfigBufferBound(t *testing.T) {
	b := nativeConfigBuffer{data: make([]byte, 0, 4)}
	if n, e := b.Write([]byte("1234")); n != 4 || e != nil {
		t.Fatal(n, e)
	}
	if n, e := b.Write([]byte("5")); n != 0 || e == nil || !b.overflow || string(b.data) != "1234" {
		t.Fatal(n, e, b.overflow)
	}
}
func TestNormalizeNativeCLI(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"plain", "hostname Test\n", "hostname Test\n"},
		{"no final LF", "hostname Test", "hostname Test\n"},
		{"SGR reset", "hostname Test\n\x1b[m", "hostname Test\n"},
		{"erase line", "hostname Test\ninterface Home\x1b[K", "hostname Test\ninterface Home\n"},
		{"CRLF", "hostname Test\r\n\x1b[K", "hostname Test\r\n"},
		{"empty", "", ""},
		{"suffix only", "\x1b[m", ""},
		{"unknown suffix", "hostname Test\x1b[H", ""},
		{"interior ESC", "hostname Test\x1b[K\ninterface Home\n", ""},
		{"repeated suffix", "hostname Test\x1b[m\x1b[K", ""},
		{"parameterized suffix", "hostname Test\x1b[0m", ""},
		{"truncated suffix", "hostname Test\x1b[", ""},
		{"NUL", "hostname Test\x00\x1b[K", ""},
		{"DEL", "hostname Test\x7f", ""},
		{"no room for LF", strings.Repeat("a", ub.MaxNativeConfigBytes), ""},
		{"oversized", strings.Repeat("a", ub.MaxNativeConfigBytes+1), ""},
		{"limit with LF", strings.Repeat("a", ub.MaxNativeConfigBytes-1) + "\n", strings.Repeat("a", ub.MaxNativeConfigBytes-1) + "\n"},
		{"limit with suffix", strings.Repeat("a", ub.MaxNativeConfigBytes-3) + "\x1b[K", strings.Repeat("a", ub.MaxNativeConfigBytes-3) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			got, err := normalizeNativeCLI(raw)
			if tc.want == "" {
				if !errors.Is(err, ub.ErrNativeConfig) || got != nil || !bytes.Equal(raw, make([]byte, len(raw))) {
					t.Fatal("invalid native output not rejected and cleared")
				}
			} else if err != nil || string(got) != tc.want {
				t.Fatal("normalized output mismatch", err)
			}
		})
	}
}

func TestNativeBackupHTTP(t *testing.T) {
	root := t.TempDir()
	key := strings.Repeat("ab", 32)
	secret := "native-secret-unique"
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}, nativeRead: func(context.Context) ([]byte, error) {
		return normalizeNativeCLI([]byte("hostname Test\n!\n description " + secret + "\x1b[K"))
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

func TestSuppliedStartupAndMigrationHTTP(t *testing.T) {
	root := t.TempDir()
	key := strings.Repeat("ab", 32)
	secret := "native-startup-secret-fixture"
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}}
	startup := filepath.Join(root, "startup-config.txt")
	if e := os.WriteFile(startup, []byte("hostname Test\n!\n description "+secret+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	db := filepath.Join(root, "lib/opkg/status")
	if e := os.MkdirAll(filepath.Dir(db), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(db, []byte("Package: app\nVersion: 1.0\nArchitecture: all\nStatus: install user installed\n"), 0600); e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	s.register(mux)
	call := func(method, path string, body any, auth bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, universalBackupAPI+path, strings.NewReader(string(raw)))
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
	wait := func() universalBackupJob {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; {
			var r struct {
				Job  universalBackupJob
				Busy bool
			}
			w := call("GET", "/status", nil, true)
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
				t.Fatal(w.Code, w.Body.String())
			}
			if !r.Busy {
				return r.Job
			}
			if time.Now().After(end) {
				t.Fatal("timeout")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	q := universalBackupRequest{Confirm: "BACKUP_ENCRYPTED_LOCAL", StartupSource: startup, Key: key, Paths: []string{db}}
	if w := call("POST", "/capture", q, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	plain := q
	plain.Key = ""
	plain.Confirm = "BACKUP_PLAINTEXT_LOCAL"
	if w := call("POST", "/capture", plain, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/verify", universalBackupRequest{Confirm: "VERIFY_BACKUP", StartupSource: startup}, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/capture", q, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job := wait()
	if job.Result == nil || job.State != "verified" {
		t.Fatal(job)
	}
	name := job.Result.Archive.Name
	if e := os.WriteFile(db, []byte("Package: app\nVersion: 2.0\nArchitecture: all\nStatus: install user installed\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if w := call("POST", "/inspect", universalBackupRequest{Confirm: "INSPECT_BACKUP", Name: name, Key: key}, true); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	job = wait()
	if job.Migration == nil || !job.Migration.StartupConfigSupplied || job.Migration.VersionDifferent != 1 || job.Migration.RootIncluded {
		t.Fatal(job)
	}
	path := "/migration?id=" + job.ID + "&offset=0"
	if w := call("GET", path, nil, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("GET", path, nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"version_different"`) || !strings.Contains(w.Body.String(), `"target_version":"2.0"`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/migration?id="+job.ID+"&offset=2", nil, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/verify", universalBackupRequest{Confirm: "VERIFY_BACKUP", Name: name, Key: key}, true); w.Code != 202 {
		t.Fatal(w.Code)
	}
	job = wait()
	if job.State != "verified" || job.Migration != nil {
		t.Fatal(job)
	}
	if w := call("GET", path, nil, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
}

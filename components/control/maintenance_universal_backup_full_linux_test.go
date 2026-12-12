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

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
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

	// The new direct route still requires admin authorization and rejects
	// client-supplied digests, ambiguous sources and external length errors.
	directName := "full-" + strings.Repeat("b", 32) + ".rff"
	direct := `{"confirm":"PREPARE_SELECTED_FULL_RESTORE","name":"` + directName + `"}`
	if w := request("POST", "/full-current-prepare-direct", direct, false, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, suffix := range []string{`,"digest":"` + key + `"`, `,"size":1`, `,"remote_only":true`, `,"mount_id":"` + key + `"`, `,"mount_id":"` + key + `","storage_profile_id":"` + key + `","size":1`} {
		if w := request("POST", "/full-current-prepare-direct", strings.TrimSuffix(direct, "}")+suffix+"}", true, ""); w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := request("POST", "/full-current-prepare-direct", strings.Replace(direct, "PREPARE_SELECTED_FULL_RESTORE", "ACTIVATE_CURRENT_RESTORE", 1), true, ""); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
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

// Exercise the real local archive verifier with a preparation spy. Native
// activation is intentionally not called by this test or by the direct job.
func TestUniversalPrepareSelectedFullRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "data"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}}
	ctx := context.Background()
	key := strings.Repeat("ab", 32)
	for _, encrypted := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "encrypted"}[encrypted], func(t *testing.T) {
			secret := ""
			if encrypted {
				secret = key
			}
			captured, err := s.store.FullCaptureRFF(ctx, secret, nil, ub.RFFOptions{Encrypted: encrypted, Profile: "fast"})
			if err != nil {
				t.Fatal(err)
			}
			q := fullBackupRequest{Name: captured.Archive.Name, Key: secret}
			calls := 0
			prepare := func(_ context.Context, fd *os.File, gotKey, digest, gotVersion string, report fb.Progress) (ub.FullResult, error) {
				calls++
				if fd == nil || gotKey != secret || digest != captured.SHA256 || gotVersion != version {
					t.Fatal("wrong verified identity or key")
				}
				if report != nil {
					report(1, 7)
				}
				return captured.FullResult, nil
			}
			progress := func(string, int, int64) {}
			result, err := s.prepareSelectedFullRestore(ctx, q, progress, prepare)
			if err != nil || calls != 1 || result.SHA256 != captured.SHA256 || result.Archive.Name != q.Name {
				t.Fatal(err, calls, result.Archive.Name)
			}
			calls = 0
			bad := q
			bad.Name = "full-" + strings.Repeat("f", 32) + ".rff"
			if _, err = s.prepareSelectedFullRestore(ctx, bad, progress, prepare); err == nil || calls != 0 {
				t.Fatal("missing copy was prepared")
			}
			if encrypted {
				bad = q
				bad.Key = strings.Repeat("cd", 32)
				if _, err = s.prepareSelectedFullRestore(ctx, bad, progress, prepare); !errors.Is(err, ub.ErrEncryption) || calls != 0 {
					t.Fatal("wrong key was prepared", err)
				}
			}
			badPrepare := func(context.Context, *os.File, string, string, string, fb.Progress) (ub.FullResult, error) {
				return ub.FullResult{}, nil
			}
			if _, err = s.prepareSelectedFullRestore(ctx, q, progress, badPrepare); !errors.Is(err, ub.ErrRestorePlan) {
				t.Fatal("mismatched result accepted", err)
			}
		})
	}
}

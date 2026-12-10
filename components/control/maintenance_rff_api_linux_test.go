//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/backupupload"
	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func TestRFFRecoveryAPIUsesSeparateSpool(t *testing.T) {
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "application"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	producer := ub.Store{Root: source, Dir: filepath.Join(source, "store")}
	key := strings.Repeat("ab", 32)
	captured, err := producer.FullCaptureRFF(context.Background(), key, nil, ub.RFFOptions{Encrypted: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := producer.FullOpen(captured.Archive.Name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	active := t.TempDir()
	spool := t.TempDir()
	service := &universalBackupService{
		store:        ub.Store{Root: active, Dir: filepath.Join(active, "never-written")},
		rffOpenSpool: func() (*os.File, error) { return os.Open(spool) },
	}
	mux := http.NewServeMux()
	service.register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	send := func(method, path string, body []byte, authorized bool) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+universalBackupAPI+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if authorized {
			req.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		if path == "/upload" {
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set(backupupload.ConfirmHeader, backupupload.ConfirmValue)
			req.Header.Set(backupupload.FormatHeader, "recovery-rff")
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(key)) {
			t.Fatal("key leaked")
		}
		return resp.StatusCode, data
	}
	for _, path := range []string{"/upload", "/rff-stage", "/rff-promote", "/rff-resume", "/rff-rollback", "/rff-preflight", "/rff-verify", "/rff-status", "/rff-targets"} {
		if status, _ := send("POST", path, raw, false); status != http.StatusForbidden {
			t.Fatalf("%s without authorization: %d", path, status)
		}
	}
	if code, _ := send("GET", "/rff-job", nil, false); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if code, _ := send("POST", "/rff-verify", []byte("{\"archive\":\"/opt/archive.rff\"}"), true); code != 400 {
		t.Fatal(code)
	}
	code, body := send("POST", "/upload", raw, true)
	var uploaded universalBackupJob
	if code != 200 || json.Unmarshal(body, &uploaded) != nil || uploaded.WorkerFormat == nil || !uploaded.WorkerFormat.Encrypted {
		t.Fatal(code, string(body))
	}
	for _, mustBeWritten := range []string{filepath.Join(spool, uploaded.ID+".rff")} {
		data, err := os.ReadFile(mustBeWritten)
		if err != nil || !bytes.Equal(data, raw) {
			t.Fatal("upload spool mismatch", err)
		}
	}
	wait := func() universalBackupJob {
		t.Helper()
		for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
			code, body := send("GET", "/rff-job", nil, true)
			var status struct {
				Busy bool
				Job  universalBackupJob
			}
			if code != 200 || json.Unmarshal(body, &status) != nil {
				t.Fatal(code, string(body))
			}
			if !status.Busy {
				return status.Job
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("job timeout")
		return universalBackupJob{}
	}
	body, err = json.Marshal(rffRequest{Archive: uploaded.ID, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := send("POST", "/rff-verify", body, true); code != 202 {
		t.Fatal(code)
	}
	verified := wait()
	// The ordinary CI test is unprivileged. A non-root archive fixture must be
	// rejected by the same root-ownership invariant enforced on real Entware.
	if os.Geteuid() != 0 {
		if verified.State != "failed" ||
			verified.Error != "RFF_RECOVERY_SAFETY_CHECK_FAILED" ||
			!strings.Contains(verified.ErrorDetail, `OFFLINE_MIGRATION_UNSAFE_OR_UNSUPPORTED at "opt"`) {
			t.Fatalf("unprivileged archive fixture was not rejected safely: %+v", verified)
		}
		activeEntries, activeErr := os.ReadDir(active)
		if activeErr != nil || len(activeEntries) != 0 {
			t.Fatal("active Entware fixture was written", activeErr)
		}
		return
	}
	if verified.Worker == nil || verified.Worker.Archive.SHA256 != captured.SHA256 || verified.FullPreview == nil {
		t.Fatal(verified)
	}
	body, _ = json.Marshal(rffRequest{Archive: uploaded.ID, Key: key, Mount: strings.Repeat("0", 64), Digest: captured.SHA256})
	if code, _ := send("POST", "/rff-stage", body, true); code != 400 {
		t.Fatalf("missing confirmation: %d", code)
	}
	body, _ = json.Marshal(rffRequest{Archive: uploaded.ID, Key: key, Mount: strings.Repeat("0", 64), Digest: captured.SHA256, Confirm: true})
	if code, _ := send("POST", "/rff-stage", body, true); code != 202 {
		t.Fatal(code)
	}
	if failed := wait(); failed.State != "failed" {
		t.Fatal("unknown mount accepted", failed)
	}
	entries, err := os.ReadDir(active)
	if err != nil || len(entries) != 0 {
		t.Fatal("active Entware fixture was written", err)
	}
}

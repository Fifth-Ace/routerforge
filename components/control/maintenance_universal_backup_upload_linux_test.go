//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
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

func TestUniversalBackupBrowserUpload(t *testing.T) {
	if ub.MaxArchiveBytes != backupupload.MaxArchiveBytes {
		t.Fatal("archive limit mismatch")
	}
	root := t.TempDir()
	source := filepath.Join(root, "config")
	payload := make([]byte, 192<<10)
	if _, e := rand.Read(payload); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(source, payload, 0600); e != nil {
		t.Fatal(e)
	}
	producer := ub.Store{Root: root, Dir: filepath.Join(root, "producer")}
	key := strings.Repeat("ab", 32)
	plain, e := producer.Capture(context.Background(), []string{source}, nil)
	if e != nil {
		t.Fatal(e)
	}
	encrypted, e := producer.CaptureEncrypted(context.Background(), []string{source}, key, nil)
	if e != nil {
		t.Fatal(e)
	}
	read := func(name string) []byte {
		t.Helper()
		f, e := producer.Open(name)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		b, e := io.ReadAll(f)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	plainBytes, encryptedBytes := read(plain.Archive.Name), read(encrypted.Archive.Name)
	if len(plainBytes) < 8<<10 || len(encryptedBytes) < 8<<10 {
		t.Fatal("test archive too small")
	}
	s := &universalBackupService{store: ub.Store{Root: root, Dir: filepath.Join(root, "store")}}
	mux := http.NewServeMux()
	s.register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	send := func(format string, raw []byte, auth bool) (int, string) {
		t.Helper()
		r, e := http.NewRequest("POST", srv.URL+universalBackupAPI+"/upload", bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set(backupupload.ConfirmHeader, backupupload.ConfirmValue)
		r.Header.Set(backupupload.FormatHeader, format)
		c := &http.Client{Timeout: 5 * time.Second}
		resp, e := c.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(b), key) {
			t.Fatal("key in response")
		}
		return resp.StatusCode, string(b)
	}
	count := func(want int) {
		t.Helper()
		rows, e := s.store.List()
		if e != nil || len(rows) != want {
			t.Fatalf("rows=%v e=%v want=%d", rows, e, want)
		}
	}
	if status, _ := send("tar.gz", plainBytes, false); status != 403 {
		t.Fatal(status)
	}
	count(0)
	if status, _ := send("rfub", append([]byte(strings.Repeat("cd", 32)), encryptedBytes...), true); status != 409 {
		t.Fatal(status)
	}
	count(0)
	if status, _ := send("rfub", append([]byte(key), encryptedBytes[:len(encryptedBytes)-1]...), true); status != 409 {
		t.Fatal(status)
	}
	count(0)
	for i, tc := range []struct {
		format string
		raw    []byte
		want   ub.Result
	}{{"tar.gz", plainBytes, plain}, {"rfub", append([]byte(key), encryptedBytes...), encrypted}} {
		status, body := send(tc.format, tc.raw, true)
		if status != 200 {
			t.Fatal(status, body)
		}
		var job universalBackupJob
		if json.Unmarshal([]byte(body), &job) != nil || job.Result == nil || job.Result.SHA256 != tc.want.SHA256 || job.State != "verified" {
			t.Fatal(body)
		}
		count(i + 1)
	}
	// The browser's filename is never used. Imported bytes exclude the key.
	rows, e := s.store.List()
	if e != nil {
		t.Fatal(e)
	}
	for _, a := range rows {
		f, e := s.store.Open(a.Name)
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		if ub.Encrypted(a.Name) && !bytes.Equal(b, encryptedBytes) {
			t.Fatal("RFUB bytes changed")
		}
	}

	for _, protected := range []bool{false, true} {
		activeKey := ""
		mode := "auto"
		if protected {
			activeKey = key
			mode = "auto-key"
		}
		full, err := producer.FullCaptureRFF(context.Background(), activeKey, []byte("hostname fixture\n"), nil, ub.RFFOptions{Encrypted: protected})
		if err != nil {
			t.Fatal(err)
		}
		f, err := producer.FullOpen(full.Archive.Name)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if protected {
			if status, _ := send("auto", archive, true); status != 409 {
				t.Fatalf("encrypted RFF without recovery key: %d", status)
			}
			if status, _ := send(mode, append([]byte(strings.Repeat("cd", 32)), archive...), true); status != 409 {
				t.Fatalf("encrypted RFF with invalid recovery key: %d", status)
			}
		}
		if status, _ := send(mode, append([]byte(activeKey), archive[:len(archive)-1]...), true); status != 409 {
			t.Fatalf("truncated RFF accepted: %d", status)
		}
		status, body := send(mode, append([]byte(activeKey), archive...), true)
		var job universalBackupJob
		if status != 200 || json.Unmarshal([]byte(body), &job) != nil || job.Full == nil || job.State != "full_verified" || job.Full.SHA256 != full.SHA256 || job.Full.Format.Encrypted != protected {
			t.Fatal(status, body)
		}
	}
	fullRows, err := s.store.FullList()
	if err != nil || len(fullRows) != 2 {
		t.Fatalf("expected only verified uploads: %v, %v", fullRows, err)
	}
	// Stalled client, busy exclusion, explicit cancellation; no partial publish.
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	r, e := http.NewRequest("POST", srv.URL+universalBackupAPI+"/upload", pr)
	if e != nil {
		t.Fatal(e)
	}
	r.ContentLength = int64(len(plainBytes))
	r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set(backupupload.ConfirmHeader, backupupload.ConfirmValue)
	r.Header.Set(backupupload.FormatHeader, "tar.gz")
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		resp, e := (&http.Client{Timeout: 5 * time.Second}).Do(r)
		if e == nil {
			resp.Body.Close()
		}
	}()
	var id string
	until := time.Now().Add(3 * time.Second)
	for id == "" && time.Now().Before(until) {
		s.mu.Lock()
		if s.cancel != nil {
			id = s.job.ID
		}
		s.mu.Unlock()
		if id == "" {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if id == "" {
		t.Fatal("upload did not enter running state")
	}
	if status, _ := send("tar.gz", plainBytes, true); status != 409 {
		t.Fatal("parallel upload", status)
	}
	cancelReq := httptest.NewRequest("POST", universalBackupAPI+"/cancel", strings.NewReader(`{"confirm":"CANCEL_BACKUP","id":"`+id+`"}`))
	cancelReq.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, cancelReq)
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	until = time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		s.mu.Lock()
		active := s.cancel != nil
		job := s.job
		s.mu.Unlock()
		if !active {
			if job.State != "failed" || job.Error != "BACKUP_CANCELLED" {
				t.Fatal(job)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	active := s.cancel != nil
	s.mu.Unlock()
	if active {
		t.Fatal("cancellation did not stop stalled upload")
	}
	pw.Close()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("client stuck")
	}
	count(2)
}

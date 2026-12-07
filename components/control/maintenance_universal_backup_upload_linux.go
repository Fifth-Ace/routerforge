//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/Fifth-Ace/routerforge/internal/platform/backupupload"
	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func (s *universalBackupService) upload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	in, status := backupupload.Validate(r)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": "BACKUP_UPLOAD_INVALID_REQUEST"})
		return
	}
	var random [16]byte
	if _, e := rand.Read(random[:]); e != nil {
		writeJSON(w, 500, map[string]string{"error": "BACKUP_JOB_UNAVAILABLE"})
		return
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	stream, finish, e := backupupload.Stream(w, r.WithContext(ctx))
	if e != nil {
		cancel()
		s.mu.Unlock()
		writeJSON(w, 503, map[string]string{"error": "BACKUP_UPLOAD_TRANSPORT_UNAVAILABLE"})
		return
	}
	defer finish()
	defer cancel()
	s.cancel = cancel
	s.preview = nil
	s.migration = nil
	s.job = universalBackupJob{ID: hex.EncodeToString(random[:]), Kind: "import-upload", State: "running"}
	s.mu.Unlock()

	var result ub.Result
	var key string
	// No key in a URL, header, journal or log. The RFUB prefix is not stored.
	if in.Format == "rfub" {
		var prefix [backupupload.KeyBytes]byte
		_, e = io.ReadFull(stream.Body, prefix[:])
		if e == nil {
			key = string(prefix[:])
			if !ub.ValidKey(key) {
				e = ub.ErrEncryption
			}
		}
		clear(prefix[:])
	}
	if e == nil {
		result, e = s.store.ImportReaderExact(stream.Context(), "upload."+in.Format, key, stream.Body, in.ArchiveBytes, func(n int, b int64) { s.mu.Lock(); s.job.Entries = n; s.job.Bytes = b; s.mu.Unlock() })
	}
	key = ""
	s.mu.Lock()
	s.cancel = nil
	if e != nil {
		s.job.State = "failed"
		s.job.Error = "BACKUP_UPLOAD_FAILED"
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			s.job.Error = "BACKUP_CANCELLED"
		case errors.Is(stream.Context().Err(), context.DeadlineExceeded):
			s.job.Error = "BACKUP_TIMEOUT"
		case errors.Is(e, ub.ErrEncryption):
			s.job.Error = "BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE"
		case errors.Is(e, ub.ErrLimit):
			s.job.Error = "BACKUP_LIMIT"
		case errors.Is(e, ub.ErrPublishUncertain):
			s.job.Error = "BACKUP_PUBLICATION_UNCERTAIN"
		case errors.Is(e, ub.ErrStorage), os.IsNotExist(e):
			s.job.Error = "BACKUP_STORAGE_OR_PATH_UNAVAILABLE"
		}
		job := s.job
		s.mu.Unlock()
		writeJSON(w, 409, job)
		return
	}
	s.job.State = "verified"
	if result.Skipped > 0 {
		s.job.State = "verified_partial"
	}
	s.job.Result = &result
	s.job.Entries = result.Files
	s.job.Bytes = result.Bytes
	job := s.job
	s.mu.Unlock()
	writeJSON(w, 200, job)
}

//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

type fullBackupRequest struct {
	Digest  string `json:"digest,omitempty"`
	Profile string `json:"profile,omitempty"`
	Encrypt *bool  `json:"encrypt,omitempty"`
	Confirm string `json:"confirm"`
	Key     string `json:"key,omitempty"`
	Name    string `json:"name,omitempty"`
}

func fullBackupErrorDetail(phase string, entries int, bytes int64, err error) string {
	if err == nil {
		return ""
	}
	if phase == "" {
		phase = "prepare"
	}
	detail := fmt.Sprintf("phase=%s entries=%d bytes=%d: %v", phase, entries, bytes, err)
	detail = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, detail)
	runes := []rune(detail)
	if len(runes) > 512 {
		detail = string(runes[:512]) + "…"
	}
	return detail
}

func (s *universalBackupService) fullAction(w http.ResponseWriter, r *http.Request, op string) {
	var q fullBackupRequest
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &q) != nil {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	encrypted := q.Encrypt == nil || *q.Encrypt
	valid := false
	switch op {
	case "full-capture":
		valid = q.Confirm == "CAPTURE_LIVE_ENTWARE" && q.Name == "" && ((encrypted && ub.ValidKey(q.Key)) || (!encrypted && q.Key == "")) && (q.Profile == "" || q.Profile == "fast" || q.Profile == "balanced" || q.Profile == "maximum")
	case "full-verify":
		valid = q.Confirm == "VERIFY_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil
	case "full-preview":
		valid = q.Confirm == "PREVIEW_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil
	case "full-stage":
		valid = q.Confirm == "STAGE_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && ub.ValidKey(q.Digest) && q.Profile == "" && q.Encrypt == nil
	case "full-delete":
		valid = q.Confirm == "DELETE_FULL_BACKUP" && ub.IsFullArchive(q.Name) && q.Key == "" && q.Profile == "" && q.Encrypt == nil
	}
	if !valid || (op != "full-stage" && q.Digest != "") {
		writeJSON(w, 400, map[string]string{"error": "INVALID_FULL_BACKUP_REQUEST"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	if op == "full-stage" && (s.job.Kind != "full-preview" || s.job.FullPreview == nil || s.job.Full == nil || s.job.Full.Archive.Name != q.Name || s.job.Full.SHA256 != q.Digest) {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_FULL_PREVIEW_REQUIRED"})
		return
	}
	if op == "full-delete" {
		if e := s.store.FullDelete(q.Name); e != nil {
			writeJSON(w, 409, map[string]string{"error": ub.FullErrorCode(e)})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var random [16]byte
	if _, e := rand.Read(random[:]); e != nil {
		writeJSON(w, 500, map[string]string{"error": "BACKUP_JOB_UNAVAILABLE"})
		return
	}
	// Separate from the HTTP request lifetime. Existing cancel/status and
	// schedule serialization apply unchanged. No service is stopped here.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	s.cancel = cancel
	s.preview = nil
	s.migration = nil
	s.job = universalBackupJob{ID: hex.EncodeToString(random[:]), Kind: op, State: "running", Phase: "prepare"}
	job := s.job
	go s.fullWork(ctx, cancel, op, q)
	writeJSON(w, 202, job)
}
func (s *universalBackupService) fullWork(ctx context.Context, cancel context.CancelFunc, op string, q fullBackupRequest) {
	defer cancel()
	phaseName := ""
	phaseStarted := time.Now()
	progress := func(phase string, n int, b int64) {
		if phase != phaseName {
			phaseName = phase
			phaseStarted = time.Now()
		}
		rate := int64(0)
		if elapsed := time.Since(phaseStarted).Seconds(); elapsed >= 1 {
			rate = int64(float64(b) / elapsed)
		}
		s.mu.Lock()
		s.job.BytesPerSecond = rate
		s.job.Phase = phase
		s.job.Entries = n
		s.job.Bytes = b
		s.mu.Unlock()
	}
	var result ub.FullArchiveResult
	var preview ub.RFFPreview
	var stage string
	var e error
	if op == "full-capture" {
		read := s.nativeRead
		if read == nil {
			read = readKeeneticRunningConfig
		}
		var native []byte
		native, e = read(ctx)
		if e == nil {
			result, e = s.store.FullCaptureRFF(ctx, q.Key, native, progress, ub.RFFOptions{Profile: q.Profile, Encrypted: q.Encrypt == nil || *q.Encrypt})
		}
		clear(native)
	} else if op == "full-preview" {
		result, preview, e = s.store.FullPreview(ctx, q.Name, q.Key, progress)
	} else if op == "full-stage" {
		result, stage, e = s.store.FullStage(ctx, q.Name, q.Key, q.Digest, progress)
	} else {
		result, e = s.store.FullVerifyLocal(ctx, q.Name, q.Key, progress)
	}
	q.Key = ""
	if e != nil && ctx.Err() != nil && !errors.Is(e, ub.ErrPublishUncertain) {
		e = ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	s.job.BytesPerSecond = 0
	if e != nil {
		s.job.State = "failed"
		s.job.Error = ub.FullErrorCode(e)
		phase := phaseName
		if phase == "" {
			phase = s.job.Phase
		}
		s.job.ErrorDetail = fullBackupErrorDetail(phase, s.job.Entries, s.job.Bytes, e)
		return
	}
	s.job.State = "full_verified"
	s.job.Phase = "complete"
	s.job.Full = &result
	if op == "full-preview" {
		s.job.FullPreview = &preview
	} else if op == "full-stage" {
		s.job.State = "staged"
		s.job.FullStage = stage
	}
	s.job.Entries = result.Entries
	s.job.Bytes = result.Bytes
}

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
	"path/filepath"
	"regexp"
	"strings"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

var rffTransactionRE = regexp.MustCompile("^[a-f0-9]{32}$")

type rffTarget struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type rffRequest struct {
	Archive string `json:"archive"`
	Mount   string `json:"mount,omitempty"`
	Digest  string `json:"digest,omitempty"`
	Key     string `json:"key,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
}

func (s *universalBackupService) openRFFSpool() (*os.File, error) {
	if s.rffOpenSpool != nil {
		return s.rffOpenSpool()
	}
	return ub.OpenRFFSpool(os.Getenv("ROUTERFORGE_RFF_SPOOL"))
}

func (s *universalBackupService) rffUpload(ctx context.Context, id string, src io.Reader, n int64) (ub.RFFFormat, error) {
	d, err := s.openRFFSpool()
	if err != nil {
		return ub.RFFFormat{}, err
	}
	defer d.Close()
	return ub.StoreRFFUpload(ctx, d, id, src, n)
}

func rffJobError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "BACKUP_CANCELLED"
	case errors.Is(err, context.DeadlineExceeded):
		return "BACKUP_TIMEOUT"
	case errors.Is(err, ub.ErrEncryption):
		return "BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE"
	case errors.Is(err, ub.ErrFullSpace):
		return "FULL_BACKUP_INSUFFICIENT_FREE_SPACE"
	case errors.Is(err, ub.ErrRestorePlan), errors.Is(err, ub.ErrOffline):
		return "RFF_RECOVERY_SAFETY_CHECK_FAILED"
	default:
		return "RFF_RECOVERY_UNAVAILABLE"
	}
}

func validRFFRequest(q rffRequest, op string) bool {
	if !rffTransactionRE.MatchString(q.Archive) || (q.Key != "" && !ub.ValidKey(q.Key)) {
		return false
	}
	switch op {
	case "verify":
		return q.Mount == "" && q.Digest == "" && !q.Confirm
	case "targets":
		return q.Mount == "" && q.Digest == "" && q.Key == "" && !q.Confirm
	case "preflight", "status":
		return recoveryMountRE.MatchString(q.Mount) && recoveryMountRE.MatchString(q.Digest) && ub.ValidKey(q.Key) && !q.Confirm
	default:
		return recoveryMountRE.MatchString(q.Mount) && recoveryMountRE.MatchString(q.Digest) && ub.ValidKey(q.Key) && q.Confirm
	}
}

func (s *universalBackupService) rffJobStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	s.mu.Lock()
	job, busy := s.job, s.cancel != nil
	s.mu.Unlock()
	if !strings.HasPrefix(job.Kind, "rff-") {
		job = universalBackupJob{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job, "busy": busy})
}

func (s *universalBackupService) rffAction(w http.ResponseWriter, r *http.Request, op string) {
	var q rffRequest
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &q) != nil || !validRFFRequest(q, op) {
		writeJSON(w, 400, map[string]string{"error": "RFF_RECOVERY_INVALID_REQUEST"})
		return
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		writeJSON(w, 500, map[string]string{"error": "BACKUP_JOB_UNAVAILABLE"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	s.cancel = cancel
	s.preview = nil
	s.migration = nil
	s.job = universalBackupJob{ID: hex.EncodeToString(random[:]), Kind: "rff-" + op, State: "running"}
	go s.rffRun(ctx, cancel, op, q)
	writeJSON(w, 202, s.job)
}

func (s *universalBackupService) rffRun(ctx context.Context, cancel context.CancelFunc, op string, q rffRequest) {
	defer cancel()
	var result universalBackupJob
	err := s.rffWork(ctx, op, q, &result)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	result.ID, result.Kind = s.job.ID, s.job.Kind
	if err != nil {
		result.State = "failed"
		result.Error = rffJobError(err)
		// The paths and diagnostics are visible only through the guarded job API.
		result.ErrorDetail = fullBackupErrorDetail(op, s.job.Entries, s.job.Bytes, err)
	} else {
		result.State = "verified"
	}
	s.job = result
}

func (s *universalBackupService) rffWork(ctx context.Context, op string, q rffRequest, job *universalBackupJob) error {
	spool, err := s.openRFFSpool()
	if err != nil {
		return err
	}
	defer spool.Close()
	f, err := ub.OpenRFFSpoolArchive(spool, q.Archive)
	if err != nil {
		return err
	}
	defer f.Close()
	if op == "verify" {
		result, preview, err := ub.PreviewRFFWorkerArchive(ctx, f, q.Key)
		if err != nil {
			return err
		}
		job.Worker = &ub.RFFWorkerResult{Archive: result, Transaction: q.Archive, State: "archive_verified"}
		job.FullPreview = &preview
		return nil
	}
	mounts, err := recoveryReadMounts()
	if err != nil {
		return err
	}
	if op == "targets" {
		job.WorkerTargets = []rffTarget{}
	}
	for _, m := range mounts {
		if m.FS != "ext4" || (op != "targets" && m.ID != q.Mount) {
			continue
		}
		if err := ub.CheckRFFWorkerVolume(f, m.Point, m.mountID); err != nil {
			if op != "targets" {
				return err
			}
			continue
		}
		if op == "targets" {
			job.WorkerTargets = append(job.WorkerTargets, rffTarget{m.ID, filepath.Base(m.Point)})
			continue
		}
		result, err := ub.RunRFFWorkerFile(ctx, op, f, m.Point, m.mountID, q.Archive, q.Digest, q.Key, func(n int, b int64) {
			s.mu.Lock()
			s.job.Entries, s.job.Bytes = n, b
			s.mu.Unlock()
		})
		if err != nil {
			return err
		}
		if result.Destination != "" {
			result.Destination = filepath.Base(result.Destination)
		}
		job.Worker = &result
		job.Entries, job.Bytes = result.Archive.Entries, result.Archive.Bytes
		return nil
	}
	if op == "targets" {
		return nil
	}
	return ub.ErrOffline
}

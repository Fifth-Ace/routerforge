//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

type fullBackupRequest struct {
	Size             int64  `json:"size,omitempty"`
	StorageProfileID string `json:"storage_profile_id,omitempty"`
	MountID          string `json:"mount_id,omitempty"`
	RemoteOnly       bool   `json:"remote_only,omitempty"`
	Digest           string `json:"digest,omitempty"`
	Profile          string `json:"profile,omitempty"`
	Encrypt          *bool  `json:"encrypt,omitempty"`
	Confirm          string `json:"confirm"`
	Key              string `json:"key,omitempty"`
	Name             string `json:"name,omitempty"`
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
	external := q.MountID != "" || q.StorageProfileID != ""
	switch op {
	case "full-capture":
		valid = q.Confirm == "CAPTURE_LIVE_ENTWARE" && q.Name == "" && ((encrypted && ub.ValidKey(q.Key)) || (!encrypted && q.Key == "")) && (q.Profile == "" || q.Profile == "fast" || q.Profile == "balanced" || q.Profile == "maximum")
	case "full-import":
		valid = q.Confirm == "IMPORT_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil && external && q.Size > 0 && q.Size <= ub.MaxArchiveBytes
	case "full-export":
		valid = q.Confirm == "EXPORT_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil && external && !q.RemoteOnly
	case "full-verify":
		valid = q.Confirm == "VERIFY_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil
	case "full-preview":
		valid = q.Confirm == "PREVIEW_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil
	case "full-current-prepare-direct":
		valid = q.Confirm == "PREPARE_SELECTED_FULL_RESTORE" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && q.Profile == "" && q.Encrypt == nil && !q.RemoteOnly && q.Digest == "" && ((!external && q.Size == 0) || (external && q.Size > 0 && q.Size <= ub.MaxArchiveBytes))
	case "full-current-prepare":
		valid = q.Confirm == "PREPARE_CURRENT_RESTORE" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && ub.ValidKey(q.Digest) && q.Profile == "" && q.Encrypt == nil
	case "full-stage":
		valid = q.Confirm == "STAGE_FULL_BACKUP" && ub.IsFullArchive(q.Name) && (q.Key == "" || ub.ValidKey(q.Key)) && ub.ValidKey(q.Digest) && q.Profile == "" && q.Encrypt == nil
	case "full-delete":
		valid = q.Confirm == "DELETE_FULL_BACKUP" && ub.IsFullArchive(q.Name) && q.Key == "" && q.Profile == "" && q.Encrypt == nil
	}
	if !valid || (op != "full-import" && op != "full-current-prepare-direct" && q.Size != 0) || (op != "full-stage" && op != "full-current-prepare" && q.Digest != "") ||
		(q.MountID != "" && ((op != "full-capture" && op != "full-export" && op != "full-import" && op != "full-current-prepare-direct") || !recoveryMountRE.MatchString(q.MountID))) ||
		(q.StorageProfileID != "" && (q.MountID != "" || !recoveryMountRE.MatchString(q.StorageProfileID) || (op != "full-capture" && op != "full-export" && op != "full-import" && op != "full-current-prepare-direct"))) ||
		(q.RemoteOnly && (op != "full-capture" || !external)) {
		writeJSON(w, 400, map[string]string{"error": "INVALID_FULL_BACKUP_REQUEST"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	if (op == "full-stage" || op == "full-current-prepare") && (s.job.Kind != "full-preview" || s.job.FullPreview == nil || s.job.Full == nil || s.job.Full.Archive.Name != q.Name || s.job.Full.SHA256 != q.Digest) {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_FULL_PREVIEW_REQUIRED"})
		return
	}
	if op == "full-current-prepare" && s.job.Full.Format.Encrypted != (q.Key != "") {
		writeJSON(w, 400, map[string]string{"error": "INVALID_ENCRYPTION_KEY_OR_DESTINATION"})
		return
	}
	if op == "full-current-prepare-direct" {
		state, err := ub.CurrentRestoreStatus()
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_CURRENT_JOURNAL_UNAVAILABLE"})
			return
		}
		if state != "idle" {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_CURRENT_RESTORE_PENDING"})
			return
		}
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
		if elapsed := time.Since(phaseStarted).Seconds(); elapsed >= 1 && phase != "remote-verify" {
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
		result, e = s.store.FullCaptureRFF(ctx, q.Key, progress, ub.RFFOptions{Profile: q.Profile, Encrypted: q.Encrypt == nil || *q.Encrypt})
	} else if op == "full-import" {
		progress("receive", 0, 0)
		e = s.readFullExternal(ctx, q, func(reader io.Reader) error {
			var err error
			result, err = s.store.FullImportExact(ctx, reader, q.Key, q.Size, progress)
			return err
		})
	} else if op == "full-preview" {
		result, preview, e = s.store.FullPreview(ctx, q.Name, q.Key, progress)
	} else if op == "full-current-prepare-direct" {
		result, e = s.prepareSelectedFullRestore(ctx, q, progress, ub.PrepareCurrentRestore)
	} else if op == "full-current-prepare" {
		var fd *os.File
		fd, e = s.store.FullOpen(q.Name)
		if e == nil {
			result.FullResult, e = ub.PrepareCurrentRestore(ctx, fd, q.Key, q.Digest, version, func(n int, b int64) { progress("prepare", n, b) })
			fd.Close()
		}
	} else if op == "full-stage" {
		result, stage, e = s.store.FullStage(ctx, q.Name, q.Key, q.Digest, progress)
	} else {
		result, e = s.store.FullVerifyLocal(ctx, q.Name, q.Key, progress)
	}
	localRetained := result.Archive.Name != ""
	externalCopied := false
	if e == nil && (q.MountID != "" || q.StorageProfileID != "") && op != "full-import" && op != "full-current-prepare-direct" {
		s.mu.Lock()
		s.job.TransferTotal = result.Archive.Size
		s.mu.Unlock()
		progress("transfer", result.Entries, 0)
		e = s.transferFullBackup(ctx, q, result, progress)
		externalCopied = e == nil
		if externalCopied && q.RemoteOnly {
			e = s.store.FullDelete(result.Archive.Name)
			localRetained = e != nil
		}
	}
	q.Key = ""
	if e != nil && ctx.Err() != nil && !errors.Is(e, ub.ErrPublishUncertain) {
		e = ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	s.job.BytesPerSecond = 0
	s.job.ExternalCopied = externalCopied
	if (q.MountID != "" || q.StorageProfileID != "" || op == "full-current-prepare-direct") && localRetained {
		s.job.Full = &result
	}
	if e != nil {
		s.job.State = "failed"
		s.job.Error = ub.FullErrorCode(e)
		if errors.Is(e, errUniversalExport) || errors.Is(e, errNativeBackup) {
			s.job.Error = e.Error()
		}
		phase := phaseName
		if phase == "" {
			phase = s.job.Phase
		}
		s.job.ErrorDetail = fullBackupErrorDetail(phase, s.job.Entries, s.job.Bytes, e)
		return
	}
	s.job.State = "full_verified"
	s.job.Phase = "complete"
	if localRetained {
		s.job.Full = &result
	}
	if op == "full-current-prepare" || op == "full-current-prepare-direct" {
		s.job.State = "current_prepared"
	}
	if op == "full-preview" {
		s.job.FullPreview = &preview
	} else if op == "full-stage" {
		s.job.State = "staged"
		s.job.FullStage = stage
	}
	s.job.Entries = result.Entries
	s.job.Bytes = result.Bytes
}

// Prepare a selected copy as one serialized server job. The verified digest is
// supplied to the unchanged recovery engine, not accepted from the browser.
// This function never arms the worker or replaces live files.
func (s *universalBackupService) prepareSelectedFullRestore(ctx context.Context, q fullBackupRequest, progress ub.FullProgress, prepare func(context.Context, *os.File, string, string, string, fb.Progress) (ub.FullResult, error)) (ub.FullArchiveResult, error) {
	var result ub.FullArchiveResult
	var err error
	if q.MountID != "" || q.StorageProfileID != "" {
		progress("receive", 0, 0)
		err = s.readFullExternal(ctx, q, func(reader io.Reader) error {
			result, err = s.store.FullImportExact(ctx, reader, q.Key, q.Size, progress)
			return err
		})
	} else {
		result, err = s.store.FullVerifyLocal(ctx, q.Name, q.Key, progress)
	}
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if !ub.IsFullArchive(result.Archive.Name) || !ub.ValidKey(result.SHA256) || result.Format.Encrypted != (q.Key != "") {
		return result, ub.ErrRestorePlan
	}
	fd, err := s.store.FullOpen(result.Archive.Name)
	if err != nil {
		return result, err
	}
	defer fd.Close()
	progress("prepare", 0, 0)
	prepared, err := prepare(ctx, fd, q.Key, result.SHA256, version, func(n int, b int64) { progress("prepare", n, b) })
	if err != nil {
		return result, err
	}
	if prepared.SHA256 != result.SHA256 || prepared.Format.Encrypted != result.Format.Encrypted {
		return result, ub.ErrRestorePlan
	}
	result.FullResult = prepared
	return result, nil
}

func (s *universalBackupService) transferFullBackup(ctx context.Context, q fullBackupRequest, result ub.FullArchiveResult, progress ub.FullProgress) error {
	if result.Archive.Size <= 0 || result.Archive.Size > ub.MaxArchiveBytes {
		return ub.ErrLimit
	}
	f, err := s.store.FullOpen(result.Archive.Name)
	if err != nil {
		return err
	}
	defer f.Close()
	source := &fullTransferReader{source: f, entries: result.Entries, total: result.Archive.Size, progress: progress}
	if q.StorageProfileID != "" {
		p, err := s.nativeProfile(q.StorageProfileID, false)
		if err != nil {
			return errNativeBackup
		}
		return s.publishNative(ctx, p, result.Archive.Name, result.SHA256, result.Archive.Size, source)
	}
	return exportVerifiedArchive(ctx, q.MountID, result.Archive.Name, result.SHA256, source)
}

type fullTransferReader struct {
	source   io.Reader
	entries  int
	total    int64
	bytes    int64
	progress ub.FullProgress
}

func (r *fullTransferReader) Read(buffer []byte) (int, error) {
	n, err := r.source.Read(buffer)
	r.bytes += int64(n)
	phase := "transfer"
	if err == io.EOF && r.bytes == r.total {
		phase = "remote-verify"
	}
	r.progress(phase, r.entries, r.bytes)
	return n, err
}

func (s *universalBackupService) externalArchives(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if id := query.Get("storage_profile_id"); r.Method == http.MethodGet && len(query) == 1 && len(query["storage_profile_id"]) == 1 && recoveryMountRE.MatchString(id) {
		profile, err := s.nativeProfile(id, false)
		var rows []ub.Archive
		if err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			defer cancel()
			err = s.withNativeProfile(ctx, profile, func(share *nativeBackupShare) error {
				rows, err = share.archives(ctx)
				return err
			})
		}
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": errNativeBackup.Error()})
			return
		}
		writeJSON(w, 200, rows)
		return
	}

	if r.Method != http.MethodGet || len(query) != 1 || len(query["mount_id"]) != 1 || !recoveryMountRE.MatchString(query.Get("mount_id")) {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	data, err := recoveryStorageCall(r.Context(), "list-ubr", query.Get("mount_id"), "", nil)
	if err != nil {
		writeJSON(w, 409, map[string]string{"error": errUniversalExport.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *universalBackupService) readFullExternal(ctx context.Context, q fullBackupRequest, consume func(io.Reader) error) error {
	if q.StorageProfileID == "" {
		return readVerifiedExternal(ctx, q.MountID, q.Name, consume)
	}
	return s.readNativeArchive(ctx, q.StorageProfileID, q.Name, q.Size, consume)
}

func (s *universalBackupService) readNativeArchive(ctx context.Context, id, name string, expected int64, consume func(io.Reader) error) error {
	if !externalExportName(name) {
		return errNativeBackup
	}

	p, err := s.nativeProfile(id, false)
	if err != nil {
		return errNativeBackup
	}
	return s.withNativeProfile(ctx, p, func(share *nativeBackupShare) error {
		return share.read(ctx, name, func(source io.Reader, size int64) error {
			if expected > 0 && size != expected {
				return errNativeBackup
			}
			return consume(&nativeBoundReader{source: source, check: func() error {
				marker, err := share.binding(ctx, false)
				if err != nil || marker != p.Binding {
					return errNativeBackup
				}
				return nil
			}})
		})
	})
}

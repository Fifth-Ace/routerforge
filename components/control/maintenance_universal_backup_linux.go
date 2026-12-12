//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

const universalBackupAPI = "/v1/files/universal-backup"

var universalBackup = &universalBackupService{store: ub.Store{Root: "/opt", Dir: "/opt/var/lib/routerforge/universal-backup"}}

type universalBackupJob struct {
	ID                   string                   `json:"id"`
	Kind                 string                   `json:"kind"`
	State                string                   `json:"state"`
	Entries              int                      `json:"entries"`
	Bytes                int64                    `json:"bytes"`
	Error                string                   `json:"error,omitempty"`
	ErrorDetail          string                   `json:"error_detail,omitempty"`
	Result               *ub.Result               `json:"result,omitempty"`
	Worker               *ub.RFFWorkerResult      `json:"worker,omitempty"`
	WorkerFormat         *ub.RFFFormat            `json:"worker_format,omitempty"`
	WorkerTargets        []rffTarget              `json:"worker_targets,omitempty"`
	Full                 *ub.FullArchiveResult    `json:"full,omitempty"`
	FullPreview          *ub.RFFPreview           `json:"full_preview,omitempty"`
	FullStage            string                   `json:"full_stage,omitempty"`
	Phase                string                   `json:"phase,omitempty"`
	TransferTotal        int64                    `json:"transfer_total,omitempty"`
	ExternalCopied       bool                     `json:"external_copied,omitempty"`
	BytesPerSecond       int64                    `json:"bytes_per_second,omitempty"`
	Recovery             *ub.RecoveryResult       `json:"recovery,omitempty"`
	ApplyPlan            *ub.ApplyPlan            `json:"apply_plan,omitempty"`
	DirectoryPreparation *ub.DirectoryPreparation `json:"directory_preparation,omitempty"`
	Migration            *ub.MigrationSummary     `json:"migration,omitempty"`
	ApplyReceipt         *ub.ApplyReceipt         `json:"apply_receipt,omitempty"`
}
type universalBackupService struct {
	store          ub.Store
	mu             sync.Mutex
	job            universalBackupJob
	cancel         context.CancelFunc
	preview        []ub.Entry
	migration      []ub.MigrationRow
	nativeRead     func(context.Context) ([]byte, error)
	rffOpenSpool   func() (*os.File, error)
	scheduleFault  bool
	scheduleExport func(context.Context, universalBackupRequest) (ub.Result, error)
}
type universalBackupRequest struct {
	Confirm          string     `json:"confirm"`
	Paths            []string   `json:"paths,omitempty"`
	Name             string     `json:"name,omitempty"`
	ID               string     `json:"id,omitempty"`
	Profile          ub.Profile `json:"profile,omitempty"`
	Key              string     `json:"key,omitempty"`
	StorageProfileID string     `json:"storage_profile_id,omitempty"`
	MountID          string     `json:"mount_id,omitempty"`
	Source           string     `json:"source,omitempty"`
	Digest           string     `json:"digest,omitempty"`
	All              bool       `json:"all,omitempty"`
	NativeConfig     bool       `json:"native_config,omitempty"`
	StartupSource    string     `json:"startup_source,omitempty"`
}

func registerUniversalBackupRoutes(mux *http.ServeMux) { universalBackup.register(mux) }
func (s *universalBackupService) register(mux *http.ServeMux) {
	// The existing files namespace is root-session / same-origin guarded by Core,
	// including reads. No new Core proxy exception or package execution rights.
	mux.HandleFunc(universalBackupAPI+"/schedules", adminFileAccessOnly(false, s.scheduleStatus))
	mux.HandleFunc(universalBackupAPI+"/schedule", mutationOnly(s.scheduleAction))
	mux.HandleFunc(universalBackupAPI+"/mounts", adminFileAccessOnly(false, s.mounts))
	mux.HandleFunc(universalBackupAPI+"/storage-profiles", adminFileAccessOnly(false, s.storageProfiles))
	mux.HandleFunc(universalBackupAPI+"/storage-profile", mutationOnly(s.changeStorageProfile))
	mux.HandleFunc(universalBackupAPI+"/status", adminFileAccessOnly(false, s.status))
	mux.HandleFunc(universalBackupAPI+"/rff-job", adminFileAccessOnly(false, s.rffJobStatus))
	mux.HandleFunc(universalBackupAPI+"/discover", adminFileAccessOnly(false, s.discover))
	mux.HandleFunc(universalBackupAPI+"/package", adminFileAccessOnly(false, s.pkg))
	mux.HandleFunc(universalBackupAPI+"/external-archives", adminFileAccessOnly(false, s.externalArchives))
	mux.HandleFunc(universalBackupAPI+"/download", adminFileAccessOnly(true, s.download))
	mux.HandleFunc(universalBackupAPI+"/preview", adminFileAccessOnly(false, s.previewPage))
	mux.HandleFunc(universalBackupAPI+"/migration", adminFileAccessOnly(false, s.migrationPage))
	mux.HandleFunc(universalBackupAPI+"/upload", mutationOnly(s.upload))
	for _, op := range []string{"verify", "targets", "preflight", "stage", "promote", "status", "resume", "rollback"} {
		op := op
		mux.HandleFunc(universalBackupAPI+"/rff-"+op, mutationOnly(func(w http.ResponseWriter, r *http.Request) { s.rffAction(w, r, op) }))
	}
	mux.HandleFunc(universalBackupAPI+"/full-current-status", adminFileAccessOnly(false, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
			return
		}
		state, err := ub.CurrentRestoreStatus()
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_CURRENT_JOURNAL_UNAVAILABLE"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]string{"state": state})
	}))
	mux.HandleFunc(universalBackupAPI+"/full-current-discard", mutationOnly(s.discardCurrentRestore))
	mux.HandleFunc(universalBackupAPI+"/full-current-activate", mutationOnly(s.activateCurrentRestore))
	mux.HandleFunc(universalBackupAPI+"/full-current-forget", mutationOnly(s.forgetCurrentRestore))
	for _, op := range []string{"full-capture", "full-verify", "full-preview", "full-stage", "full-current-prepare", "full-current-prepare-direct", "full-delete", "full-export", "full-import"} {
		op := op
		mux.HandleFunc(universalBackupAPI+"/"+op, mutationOnly(func(w http.ResponseWriter, r *http.Request) { s.fullAction(w, r, op) }))
	}
	for _, op := range []string{"capture", "verify", "cancel", "save-profile", "delete-profile", "delete", "export", "import", "inspect", "restore-stage", "apply-preview", "apply", "apply-prepare-dirs", "apply-rollback", "apply-forget"} {
		op := op
		mux.HandleFunc(universalBackupAPI+"/"+op, mutationOnly(func(w http.ResponseWriter, r *http.Request) { s.action(w, r, op) }))
	}
}
func (s *universalBackupService) mounts(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	mounts, e := recoveryReadMounts()
	if e != nil {
		writeJSON(w, 503, map[string]string{"error": "MOUNT_TABLE_UNAVAILABLE"})
		return
	}
	// This is an advisory classification. Export still checks st_dev on the
	// opened destination and enforces the existing backend boundary.
	if info, err := os.Stat(s.store.Root); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			dev := uint64(st.Dev)
			classifyUniversalBackupMounts(mounts, fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev)))
		}
	}
	writeJSON(w, 200, map[string]any{"mounts": mounts})
}

func classifyUniversalBackupMounts(mounts []recoveryMount, sourceDevice string) {
	for i := range mounts {
		mounts[i].SameFilesystem = nil
		if sourceDevice != "" && mounts[i].device != "" {
			same := mounts[i].device == sourceDevice
			mounts[i].SameFilesystem = &same
		}
	}
}
func (s *universalBackupService) status(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	s.mu.Lock()
	job := s.job
	s.mu.Unlock()
	// Avoid synchronous filesystem work while a capture/verify is running. An
	// unavailable filesystem must not hold the progress mutex.
	if job.State == "running" || job.State == "cancelling" {
		writeJSON(w, 200, map[string]any{"job": job, "busy": true})
		return
	}
	full, fe := s.store.FullList()
	rows, e := s.store.List()
	profiles, pe := s.store.Profiles()
	if e != nil || pe != nil {
		writeJSON(w, 200, map[string]any{"job": job, "busy": false, "storage_error": "BACKUP_STORAGE_UNAVAILABLE", "archives": []ub.Archive{}, "profiles": []ub.Profile{}})
		return
	}
	journals, je := s.store.ApplyJournals()
	stages, se := s.store.RecoveryStages()
	writeJSON(w, 200, map[string]any{"job": job, "busy": false, "archives": rows, "profiles": profiles, "apply_journals": journals, "apply_journals_error": je != nil, "recovery_stages": stages, "recovery_stages_error": se != nil, "full_archives": full, "full_storage_error": fe != nil})
}
func (s *universalBackupService) discover(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	packages, e := s.store.Packages()
	state := "ready"
	if e != nil {
		state = "unavailable"
		packages = []ub.Package{}
	}
	writeJSON(w, 200, map[string]any{"presets": s.store.Presets(), "packages": packages, "package_state": state})
}
func (s *universalBackupService) pkg(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if len(q) != 1 || len(q["name"]) != 1 {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	p, e := s.store.PackagePaths(q.Get("name"))
	if e != nil {
		writeJSON(w, 409, map[string]string{"error": "PACKAGE_PLAN_UNAVAILABLE"})
		return
	}
	writeJSON(w, 200, p)
}
func (s *universalBackupService) download(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if len(q) != 1 || len(q["name"]) != 1 {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	name := q.Get("name")
	var f *os.File
	var e error
	if ub.IsFullArchive(name) {
		f, e = s.store.FullOpen(name)
	} else {
		f, e = s.store.Open(name)
	}
	if e != nil {
		writeJSON(w, 404, map[string]string{"error": "BACKUP_NOT_FOUND"})
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_STORAGE_UNAVAILABLE"})
		return
	}
	if ub.Encrypted(name) || ub.IsFullArchive(name) {
		w.Header().Set("Content-Type", "application/octet-stream")
	} else {
		w.Header().Set("Content-Type", "application/gzip")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// Preview data is in memory only for the last completed inspect operation.
// Page it rather than serializing all entries on every status poll.
func (s *universalBackupService) previewPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, e := strconv.Atoi(q.Get("offset"))
	if len(q) != 2 || len(q["id"]) != 1 || len(q["offset"]) != 1 || e != nil || offset < 0 {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	s.mu.Lock()
	if s.cancel != nil || s.job.Kind != "inspect" || s.job.Result == nil || s.job.ID != q.Get("id") || offset > len(s.preview) {
		s.mu.Unlock()
		writeJSON(w, 409, map[string]string{"error": "BACKUP_PREVIEW_EXPIRED"})
		return
	}
	total := len(s.preview)
	end := offset + 100
	if end > total {
		end = total
	}
	page := append([]ub.Entry{}, s.preview[offset:end]...)
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"entries": page, "total": total, "offset": offset})
}
func (s *universalBackupService) action(w http.ResponseWriter, r *http.Request, op string) {
	var q universalBackupRequest
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &q) != nil {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	expected := map[string]string{"capture": "BACKUP_PLAINTEXT_LOCAL", "verify": "VERIFY_BACKUP", "cancel": "CANCEL_BACKUP", "save-profile": "SAVE_BACKUP_PROFILE", "delete-profile": "DELETE_BACKUP_PROFILE", "delete": "DELETE_BACKUP", "export": "EXPORT_ENCRYPTED_BACKUP", "import": "IMPORT_BACKUP", "inspect": "INSPECT_BACKUP", "restore-stage": "RESTORE_TO_PRIVATE_DIRECTORY", "apply-preview": "PREVIEW_LIVE_RESTORE", "apply": "APPLY_QUIESCENT_FILES", "apply-prepare-dirs": "PREPARE_QUIESCENT_DIRECTORIES", "apply-rollback": "ROLLBACK_QUIESCENT_FILES", "apply-forget": "FORGET_RESTORE_SAFETY_COPY"}[op]
	if op == "capture" && q.Confirm == "BACKUP_ENCRYPTED_LOCAL" {
		expected = q.Confirm
	}
	if op == "export" && externalPlainName.MatchString(q.Name) {
		expected = "EXPORT_PLAINTEXT_BACKUP"
	}
	if (q.NativeConfig || q.StartupSource != "") && (op != "capture" || expected != "BACKUP_ENCRYPTED_LOCAL") {
		writeJSON(w, 400, map[string]string{"error": "BACKUP_KEENETICOS_REQUIRES_ENCRYPTION"})
		return
	}
	if q.Confirm != expected {
		writeJSON(w, 400, map[string]string{"error": "CONFIRMATION_REQUIRED"})
		return
	}
	// Keys are accepted only in the POST body for encrypted capture/verify/export.
	if q.StorageProfileID != "" && (q.MountID != "" || !recoveryMountRE.MatchString(q.StorageProfileID) || (op != "capture" && op != "export" && op != "import")) {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	external := q.MountID != "" || q.StorageProfileID != ""

	requiresKey := op == "capture" && expected == "BACKUP_ENCRYPTED_LOCAL" || (op == "verify" || op == "export" || op == "inspect" || op == "restore-stage") && ub.Encrypted(q.Name) || op == "import" && external && ub.Encrypted(q.Name)
	allowsKey := op == "import" && !external
	if requiresKey && !ub.ValidKey(q.Key) || !requiresKey && q.Key != "" && (!allowsKey || !ub.ValidKey(q.Key)) || q.MountID != "" && (!recoveryMountRE.MatchString(q.MountID) || op != "capture" && op != "export" && op != "import") || op == "export" && (!externalSelectiveName(q.Name) || (q.StorageProfileID == "" && !recoveryMountRE.MatchString(q.MountID))) || op != "import" && q.Source != "" || op != "restore-stage" && op != "apply" && op != "apply-prepare-dirs" && q.Digest != "" || op != "restore-stage" && q.All {
		writeJSON(w, 400, map[string]string{"error": "INVALID_ENCRYPTION_KEY_OR_DESTINATION"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if op == "cancel" {
		if s.cancel == nil || s.job.ID != q.ID {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_JOB_NOT_ACTIVE"})
			return
		}
		s.job.State = "cancelling"
		s.cancel()
		writeJSON(w, 200, s.job)
		return
	}
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	if strings.HasPrefix(op, "apply") && (len(q.Paths) != 0 || q.Profile.ID != "" || q.Profile.Name != "" || len(q.Profile.Paths) != 0 || q.Name == "") {
		writeJSON(w, 400, map[string]string{"error": "INVALID_RESTORE_REQUEST"})
		return
	}
	switch op {
	case "apply":
		if s.job.Kind != "apply-preview" || s.job.State != "planned" || s.job.ID != q.ID || s.job.ApplyPlan == nil || s.job.ApplyPlan.Stage != q.Name || s.job.ApplyPlan.Digest != q.Digest {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_PREVIEW_REQUIRED"})
			return
		}
	case "apply-prepare-dirs":
		if s.job.Kind != "apply-preview" || s.job.State != "directories_required" || s.job.ID != q.ID || s.job.ApplyPlan == nil || s.job.ApplyPlan.Stage != q.Name || q.Digest == "" || s.job.ApplyPlan.Digest != q.Digest || len(s.job.ApplyPlan.Directories) == 0 {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_DIRECTORY_PREVIEW_REQUIRED"})
			return
		}
	case "apply-preview", "apply-rollback":
	case "apply-forget":
		if e := s.store.ForgetApply(q.Name); e != nil {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_SAFETY_COPY_DELETE_FAILED"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	case "import":
		if q.MountID != "" || q.StorageProfileID != "" {
			if q.Source != "" || !externalSelectiveName(q.Name) || (q.StorageProfileID == "" && !recoveryMountRE.MatchString(q.MountID)) {
				writeJSON(w, 400, map[string]string{"error": "INVALID_IMPORT_SOURCE"})
				return
			}
		} else if q.Name != "" || q.Source == "" {
			writeJSON(w, 400, map[string]string{"error": "INVALID_IMPORT_SOURCE"})
			return
		}
	case "restore-stage":
		if s.job.Kind != "inspect" || s.job.ID != q.ID || s.job.Result == nil || s.job.Result.Archive.Name != q.Name || s.job.Result.SHA256 != q.Digest || len(s.preview) == 0 || q.All && len(q.Paths) != 0 || !q.All && (len(q.Paths) == 0 || len(q.Paths) > ub.MaxPaths) {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_PREVIEW_REQUIRED"})
			return
		}
	case "save-profile", "delete-profile", "delete":
		var e error
		if op == "delete" {
			e = s.store.Delete(q.Name)
		} else {
			e = s.store.SaveProfile(q.Profile, op == "delete-profile")
		}
		if e != nil {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_MUTATION_FAILED"})
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	case "capture":
		if (q.NativeConfig || q.StartupSource != "") && len(q.Paths) == 0 {
			break
		}
		paths, e := ub.Normalize(s.store.Root, q.Paths, s.store.Dir)
		if e != nil {
			writeJSON(w, 400, map[string]string{"error": "INVALID_BACKUP_PATHS"})
			return
		}
		q.Paths = paths
	case "verify", "inspect":
		if q.Name == "" {
			writeJSON(w, 400, map[string]string{"error": "BACKUP_NAME_REQUIRED"})
			return
		}
	}
	var random [16]byte
	if _, e := rand.Read(random[:]); e != nil {
		writeJSON(w, 500, map[string]string{"error": "BACKUP_JOB_UNAVAILABLE"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	s.cancel = cancel
	s.preview = nil
	s.migration = nil
	s.job = universalBackupJob{ID: hex.EncodeToString(random[:]), Kind: op, State: "running"}
	job := s.job
	go s.work(ctx, cancel, op, q)
	writeJSON(w, 202, job)
}
func (s *universalBackupService) work(ctx context.Context, cancel context.CancelFunc, op string, q universalBackupRequest) {
	defer cancel()
	var result ub.Result
	var full ub.FullArchiveResult
	var externalCopied bool
	var manifest ub.Manifest
	var migration ub.MigrationReport
	var recovery ub.RecoveryResult
	var applyPlan ub.ApplyPlan
	var applyReceipt ub.ApplyReceipt
	var prepared ub.DirectoryPreparation
	var e error
	progress := func(n int, b int64) { s.mu.Lock(); s.job.Entries = n; s.job.Bytes = b; s.mu.Unlock() }
	if op == "capture" {
		var read func(context.Context) ([]byte, error)
		if q.NativeConfig {
			read = s.nativeRead
			if read == nil {
				read = readKeeneticRunningConfig
			}
		}
		if q.StartupSource != "" {
			result, e = s.store.CaptureRouterWithStartupEncrypted(ctx, q.Paths, q.Key, q.StartupSource, read, progress)
		} else if q.NativeConfig {
			result, e = s.store.CaptureRouterEncrypted(ctx, q.Paths, q.Key, read, progress)
		} else if q.Key != "" {
			result, e = s.store.CaptureEncrypted(ctx, q.Paths, q.Key, progress)
		} else {
			result, e = s.store.Capture(ctx, q.Paths, progress)
		}
		if e == nil && (q.MountID != "" || q.StorageProfileID != "") {
			q.Name = result.Archive.Name
			_, e = s.export(ctx, q)
			externalCopied = e == nil
		}
	} else if op == "export" {
		result, e = s.export(ctx, q)
	} else if op == "import" {
		if q.MountID != "" || q.StorageProfileID != "" {
			result, e = s.importExternal(ctx, q, progress)
		} else {
			result, full, e = s.store.ImportLocalDetected(ctx, q.Source, q.Key, progress, func(phase string, n int, b int64) {
				s.mu.Lock()
				s.job.Kind, s.job.Phase = "full-import", phase
				s.job.Entries, s.job.Bytes = n, b
				s.mu.Unlock()
			})
		}
	} else if op == "inspect" {
		result, manifest, migration, e = s.store.InspectMigration(ctx, q.Name, q.Key)
	} else if op == "restore-stage" {
		recovery, e = s.store.RestoreStage(ctx, q.Name, q.Key, q.Digest, q.Paths, q.All, progress)
	} else if op == "apply-preview" {
		applyPlan, e = s.store.PreviewApply(ctx, q.Name)
	} else if op == "apply-prepare-dirs" {
		prepared, e = s.store.PrepareApplyDirectories(ctx, q.Name, q.Digest, progress)
	} else if op == "apply" {
		applyReceipt, e = s.store.Apply(ctx, q.Name, q.Digest, progress)
	} else if op == "apply-rollback" {
		applyReceipt, e = s.store.RollbackApply(ctx, q.Name)
	} else {
		result, e = s.store.VerifyKey(ctx, q.Name, q.Key)
	}
	q.Key = ""
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	s.job.ExternalCopied = externalCopied
	if op == "capture" && result.Archive.Name != "" {
		s.job.Result = &result
	}
	if op == "apply-prepare-dirs" {
		s.job.DirectoryPreparation = &prepared
		s.job.Entries = len(prepared.Created)
	}
	if applyReceipt.ID != "" {
		s.job.ApplyReceipt = &applyReceipt
	}
	if op == "apply-preview" && errors.Is(e, ub.ErrApplyConflict) && applyPlan.Digest != "" && len(applyPlan.Directories) > 0 {
		s.job.State = "directories_required"
		s.job.ApplyPlan = &applyPlan
		s.job.Entries = len(applyPlan.Directories)
		return
	}
	if e != nil {
		s.job.State = "failed"
		if op == "apply-preview" && len(applyPlan.Conflicts) > 0 {
			s.job.ApplyPlan = &applyPlan
			s.job.State = "blocked"
		}
		s.job.Error = "BACKUP_FAILED"
		switch {
		case errors.Is(e, context.Canceled):
			s.job.Error = "BACKUP_CANCELLED"
		case errors.Is(e, context.DeadlineExceeded):
			s.job.Error = "BACKUP_TIMEOUT"
		case errors.Is(e, errUniversalExport), errors.Is(e, errNativeBackup):
			s.job.Error = "BACKUP_EXTERNAL_COPY_UNAVAILABLE_OR_UNCERTAIN"
		case errors.Is(e, ub.ErrApplyRecovery):
			s.job.Error = "BACKUP_APPLY_RECOVERY_REQUIRED"
		case errors.Is(e, ub.ErrApplyConflict):
			s.job.Error = "BACKUP_APPLY_CONFLICT_OR_UNSUPPORTED_PATH"
		case errors.Is(e, ub.ErrRestorePlan):
			s.job.Error = "BACKUP_RESTORE_PLAN_INVALID_OR_CHANGED"
		case errors.Is(e, ub.ErrPublishUncertain):
			s.job.Error = "BACKUP_PUBLICATION_UNCERTAIN"
		case errors.Is(e, ub.ErrNativeConfig):
			s.job.Error = "BACKUP_KEENETICOS_CONFIG_UNAVAILABLE"
		case errors.Is(e, ub.ErrRFFFormat), errors.Is(e, ub.ErrRFFVersion), errors.Is(e, ub.ErrRFFIntegrity), errors.Is(e, ub.ErrFullSpace), errors.Is(e, ub.ErrFullMemory):
			s.job.Error = ub.FullErrorCode(e)
		case errors.Is(e, ub.ErrEncryption):
			s.job.Error = "BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE"
		case errors.Is(e, ub.ErrLimit):
			s.job.Error = "BACKUP_LIMIT"
		case errors.Is(e, ub.ErrSource):
			s.job.Error = "BACKUP_SOURCE_UNAVAILABLE_OR_CHANGED"
		case errors.Is(e, ub.ErrStorage), os.IsNotExist(e):
			s.job.Error = "BACKUP_STORAGE_OR_PATH_UNAVAILABLE"
		}
		log.Printf("universal-backup kind=%s state=%s", op, s.job.Error)
		return
	}
	if op == "apply-preview" {
		s.job.State = "planned"
		s.job.ApplyPlan = &applyPlan
		s.job.Entries = len(applyPlan.Files)
		return
	}
	if op == "apply-prepare-dirs" {
		s.job.State = "directories_prepared"
		return
	}
	if op == "apply" || op == "apply-rollback" {
		s.job.State = applyReceipt.State
		return
	}
	if op == "restore-stage" {
		s.job.State = "staged"
		s.job.Recovery = &recovery
		s.job.Entries = recovery.Entries
		s.job.Bytes = recovery.Bytes
		return
	}
	if op == "inspect" {
		s.preview = manifest.Entries
		s.migration = migration.Rows
		s.job.Migration = &migration.Summary
	}
	if full.Archive.Name != "" {
		s.job.Kind, s.job.State, s.job.Phase = "full-import", "full_verified", "complete"
		s.job.Full = &full
		s.job.Entries, s.job.Bytes = full.Entries, full.Bytes
		return
	}
	s.job.State = "verified"
	if result.Skipped > 0 {
		s.job.State = "verified_partial"
	}
	s.job.Result = &result
	s.job.Entries = result.Files
	s.job.Bytes = result.Bytes
	log.Printf("universal-backup kind=%s state=%s entries=%d bytes=%d", op, s.job.State, result.Files, result.Bytes)
}

func (s *universalBackupService) discardCurrentRestore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &body) != nil || body.Confirm != "DISCARD_CURRENT_RESTORE" {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	if err := ub.CancelCurrentRestore(); err != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_CURRENT_DISCARD_UNSAFE"})
		return
	}
	if s.job.Kind == "full-current-prepare" || s.job.Kind == "full-current-prepare-direct" {
		s.job = universalBackupJob{}
	}
	writeJSON(w, 200, map[string]string{"state": "idle"})
}

func (s *universalBackupService) activateCurrentRestore(w http.ResponseWriter, r *http.Request) {
	s.finishCurrentRestore(w, r, "ACTIVATE_CURRENT_RESTORE", true)
}

func (s *universalBackupService) forgetCurrentRestore(w http.ResponseWriter, r *http.Request) {
	s.finishCurrentRestore(w, r, "FORGET_CURRENT_RESTORE_SAFETY_COPY", false)
}

func (s *universalBackupService) finishCurrentRestore(w http.ResponseWriter, r *http.Request, confirmation string, activate bool) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &body) != nil || body.Confirm != confirmation {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	release, err := acquireAdminPackageMutation()
	if err != nil || release == nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_PACKAGE_MUTATION_BUSY"})
		return
	}
	defer release()
	if activate {
		if err = ub.LaunchCurrentRestore(r.Context()); err != nil {
			writeJSON(w, 409, map[string]string{"error": "BACKUP_CURRENT_ACTIVATION_UNAVAILABLE"})
			return
		}
		writeJSON(w, 202, map[string]string{"state": "activation_pending"})
		return
	}
	if err = ub.ForgetCurrentRestore(); err != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_CURRENT_FORGET_UNSAFE"})
		return
	}
	s.job = universalBackupJob{}
	writeJSON(w, 200, map[string]string{"state": "idle"})
}

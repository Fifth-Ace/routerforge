//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

const universalBackupAPI = "/v1/files/universal-backup"

var universalBackup = &universalBackupService{store: ub.Store{Root: "/opt", Dir: "/opt/var/lib/routerforge/universal-backup"}}

type universalBackupJob struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	State   string     `json:"state"`
	Entries int        `json:"entries"`
	Bytes   int64      `json:"bytes"`
	Error   string     `json:"error,omitempty"`
	Result  *ub.Result `json:"result,omitempty"`
}
type universalBackupService struct {
	store  ub.Store
	mu     sync.Mutex
	job    universalBackupJob
	cancel context.CancelFunc
}
type universalBackupRequest struct {
	Confirm string     `json:"confirm"`
	Paths   []string   `json:"paths,omitempty"`
	Name    string     `json:"name,omitempty"`
	ID      string     `json:"id,omitempty"`
	Profile ub.Profile `json:"profile,omitempty"`
}

func registerUniversalBackupRoutes(mux *http.ServeMux) { universalBackup.register(mux) }
func (s *universalBackupService) register(mux *http.ServeMux) {
	// The existing files namespace is root-session / same-origin guarded by Core,
	// including reads. No new Core proxy exception or package execution rights.
	mux.HandleFunc(universalBackupAPI+"/status", adminFileAccessOnly(false, s.status))
	mux.HandleFunc(universalBackupAPI+"/discover", adminFileAccessOnly(false, s.discover))
	mux.HandleFunc(universalBackupAPI+"/package", adminFileAccessOnly(false, s.pkg))
	mux.HandleFunc(universalBackupAPI+"/download", adminFileAccessOnly(true, s.download))
	for _, op := range []string{"capture", "verify", "cancel", "save-profile", "delete-profile", "delete"} {
		op := op
		mux.HandleFunc(universalBackupAPI+"/"+op, mutationOnly(func(w http.ResponseWriter, r *http.Request) { s.action(w, r, op) }))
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
	rows, e := s.store.List()
	profiles, pe := s.store.Profiles()
	if e != nil || pe != nil {
		writeJSON(w, 200, map[string]any{"job": job, "busy": false, "storage_error": "BACKUP_STORAGE_UNAVAILABLE", "archives": []ub.Archive{}, "profiles": []ub.Profile{}})
		return
	}
	writeJSON(w, 200, map[string]any{"job": job, "busy": false, "archives": rows, "profiles": profiles})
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
	f, e := s.store.Open(name)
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
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
func (s *universalBackupService) action(w http.ResponseWriter, r *http.Request, op string) {
	var q universalBackupRequest
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &q) != nil {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	expected := map[string]string{"capture": "BACKUP_PLAINTEXT_LOCAL", "verify": "VERIFY_BACKUP", "cancel": "CANCEL_BACKUP", "save-profile": "SAVE_BACKUP_PROFILE", "delete-profile": "DELETE_BACKUP_PROFILE", "delete": "DELETE_BACKUP"}[op]
	if q.Confirm != expected {
		writeJSON(w, 400, map[string]string{"error": "CONFIRMATION_REQUIRED"})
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
	switch op {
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
		paths, e := ub.Normalize(s.store.Root, q.Paths, s.store.Dir)
		if e != nil {
			writeJSON(w, 400, map[string]string{"error": "INVALID_BACKUP_PATHS"})
			return
		}
		q.Paths = paths
	case "verify":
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
	s.job = universalBackupJob{ID: hex.EncodeToString(random[:]), Kind: op, State: "running"}
	job := s.job
	go s.work(ctx, cancel, op, q)
	writeJSON(w, 202, job)
}
func (s *universalBackupService) work(ctx context.Context, cancel context.CancelFunc, op string, q universalBackupRequest) {
	defer cancel()
	var result ub.Result
	var e error
	if op == "capture" {
		result, e = s.store.Capture(ctx, q.Paths, func(n int, b int64) { s.mu.Lock(); s.job.Entries = n; s.job.Bytes = b; s.mu.Unlock() })
	} else {
		result, e = s.store.Verify(ctx, q.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	if e != nil {
		s.job.State = "failed"
		s.job.Error = "BACKUP_FAILED"
		switch {
		case errors.Is(e, context.Canceled):
			s.job.Error = "BACKUP_CANCELLED"
		case errors.Is(e, context.DeadlineExceeded):
			s.job.Error = "BACKUP_TIMEOUT"
		case errors.Is(e, ub.ErrLimit):
			s.job.Error = "BACKUP_LIMIT"
		case errors.Is(e, ub.ErrSource):
			s.job.Error = "BACKUP_SOURCE_UNAVAILABLE_OR_CHANGED"
		case errors.Is(e, ub.ErrStorage), os.IsNotExist(e):
			s.job.Error = "BACKUP_STORAGE_OR_PATH_UNAVAILABLE"
		}
		log.Printf("universal-backup kind=%s state=%s error=%q", op, s.job.Error, e.Error())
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

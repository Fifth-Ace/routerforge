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
	"strings"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

type scheduleRequest struct {
	StorageProfileID string               `json:"storage_profile_id,omitempty"`
	RemoteOnly       bool                 `json:"remote_only,omitempty"`
	Full             *ub.FullSchedule     `json:"full,omitempty"`
	Name             string               `json:"name,omitempty"`
	Calendar         *ub.CalendarSchedule `json:"calendar,omitempty"`
	Confirm          string               `json:"confirm"`
	Operation        string               `json:"operation"`
	EnableNow        bool                 `json:"enable_now,omitempty"`
	ProfileID        string               `json:"profile_id"`
	ProfileDigest    string               `json:"profile_digest,omitempty"`
	NativeConfig     bool                 `json:"native_config,omitempty"`
	Key              string               `json:"key,omitempty"`
	Hours            int                  `json:"hours,omitempty"`
	Keep             int                  `json:"keep,omitempty"`
	MountID          string               `json:"mount_id,omitempty"`
}

// Deliberate projection: no key or other secret in any API response.
type scheduleView struct {
	RemoteOnly   bool                  `json:"remote_only,omitempty"`
	External     bool                  `json:"external,omitempty"`
	Full         *ub.FullSchedule      `json:"full,omitempty"`
	Calendar     *ub.CalendarSchedule  `json:"calendar,omitempty"`
	NativeConfig bool                  `json:"native_config,omitempty"`
	History      []ub.ScheduleRun      `json:"history,omitempty"`
	Profile      ub.Profile            `json:"profile"`
	Hours        int                   `json:"hours"`
	Keep         int                   `json:"keep"`
	MountID      string                `json:"mount_id,omitempty"`
	Enabled      bool                  `json:"enabled"`
	Next         time.Time             `json:"next"`
	Last         time.Time             `json:"last"`
	State        string                `json:"state"`
	Archives     []ub.ScheduledArchive `json:"archives"`
}

func scheduleViews(rows []ub.Schedule) []scheduleView {
	out := make([]scheduleView, 0, len(rows))
	for _, r := range rows {
		out = append(out, scheduleView{RemoteOnly: r.RemoteOnly, External: r.StorageBinding != "", Full: r.Full, Calendar: r.Calendar, NativeConfig: r.NativeConfig, History: r.History, Profile: r.Profile, Hours: r.Hours, Keep: r.Keep, MountID: r.MountID, Enabled: r.Enabled, Next: r.Next, Last: r.Last, State: r.State, Archives: r.Archives})
	}
	return out
}
func (s *universalBackupService) scheduleStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scheduleFault {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_SCHEDULE_PERSISTENCE_UNCERTAIN"})
		return
	}
	if s.cancel != nil {
		writeJSON(w, 200, map[string]any{"busy": true, "job": s.job})
		return
	}
	rows, e := s.store.LoadSchedules()
	if e != nil {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_SCHEDULE_STORAGE_UNAVAILABLE"})
		return
	}
	for i := range rows {
		if rows[i].State == "running" {
			rows[i].State = "interrupted"
			rows[i].Enabled = false
		}
	}
	profiles, e := s.store.Profiles()
	if e != nil {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_SCHEDULE_STORAGE_UNAVAILABLE"})
		return
	}
	type profileChoice struct {
		ub.Profile
		Digest string `json:"digest"`
	}
	choices := make([]profileChoice, 0, len(profiles))
	for _, p := range profiles {
		choices = append(choices, profileChoice{p, ub.ProfileDigest(p)})
	}
	storageProfiles, err := s.store.LoadStorageProfiles()
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_STORAGE_PROFILE_UNAVAILABLE"})
		return
	}
	writeJSON(w, 200, map[string]any{"busy": false, "schedules": scheduleViews(rows), "profiles": choices, "storage_profiles": storageProfileViews(storageProfiles)})
}
func (s *universalBackupService) scheduleAction(w http.ResponseWriter, r *http.Request) {
	s.scheduleActionWithLease(w, r, acquireAdminPackageMutation)
}

func (s *universalBackupService) scheduleActionWithLease(w http.ResponseWriter, r *http.Request, acquire func() (func(), error)) {
	var q scheduleRequest
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &q) != nil || (q.ProfileID == "" && !(q.Operation == "create" && q.Full != nil)) {
		writeJSON(w, 400, map[string]string{"error": "INVALID_SCHEDULE"})
		return
	}
	expected := map[string]string{"create": "STORE_KEY_AND_SCHEDULE_BACKUP", "edit": "EDIT_BACKUP_SCHEDULE", "disable": "DISABLE_BACKUP_SCHEDULE", "enable": "ENABLE_BACKUP_SCHEDULE", "delete": "DELETE_BACKUP_SCHEDULE", "run-now": "RUN_BACKUP_SCHEDULE_NOW"}[q.Operation]
	if expected == "" || q.Confirm != expected || q.NativeConfig || q.Operation != "create" && (q.EnableNow || q.RemoteOnly || q.StorageProfileID != "" || q.Full != nil || q.Name != "" || q.Key != "" || q.ProfileDigest != "" || q.Keep != 0 || q.MountID != "") ||
		q.Operation != "create" && q.Operation != "edit" && (q.Hours != 0 || q.Calendar != nil) {
		writeJSON(w, 400, map[string]string{"error": "INVALID_SCHEDULE"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scheduleFault {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_SCHEDULE_PERSISTENCE_UNCERTAIN"})
		return
	}
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	rows, e := s.store.LoadSchedules()
	if e != nil {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_SCHEDULE_STORAGE_UNAVAILABLE"})
		return
	}
	at := -1
	for i := range rows {
		if rows[i].Profile.ID == q.ProfileID {
			at = i
		}
	}
	invalid := func() { writeJSON(w, 409, map[string]string{"error": "BACKUP_SCHEDULE_CONFLICT"}) }
	if q.Operation == "create" {
		if (q.RemoteOnly && q.MountID == "" && q.StorageProfileID == "") || (q.StorageProfileID != "" && (q.MountID != "" || !recoveryMountRE.MatchString(q.StorageProfileID))) || at >= 0 || len(rows) >= ub.MaxSchedules || !q.Calendar.Valid(q.Hours) || !q.Full.KeepAllowed(q.Keep) ||
			(q.Full == nil && (!ub.ValidKey(q.Key) || q.Name != "")) ||
			(q.Full != nil && (!q.Full.Valid(q.Key) || q.ProfileID != "" || q.ProfileDigest != "")) {
			invalid()
			return
		}
		var p ub.Profile
		if q.Full != nil {
			name := strings.TrimSpace(q.Name)
			if name == "" || len(name) > 120 || strings.ContainsAny(name, "\x00\r\n") {
				invalid()
				return
			}
			for _, row := range rows {
				if row.Full != nil && row.Profile.Name == name {
					invalid()
					return
				}
			}
			var id [16]byte
			if _, err := rand.Read(id[:]); err != nil {
				writeJSON(w, 500, map[string]string{"error": "BACKUP_SCHEDULE_JOB_UNAVAILABLE"})
				return
			}
			p = ub.Profile{ID: "full-" + hex.EncodeToString(id[:]), Name: name}
		} else {
			profiles, err := s.store.Profiles()
			if err != nil {
				invalid()
				return
			}
			for _, profile := range profiles {
				if profile.ID == q.ProfileID {
					p = profile
					break
				}
			}
			if p.ID == "" || ub.ProfileDigest(p) != q.ProfileDigest {
				invalid()
				return
			}
		}
		var binding string
		if q.StorageProfileID != "" {
			profiles, err := s.store.LoadStorageProfiles()
			if err == nil {
				for _, profile := range profiles {
					if profile.ID == q.StorageProfileID {
						binding = profile.Binding
						break
					}
				}
			}
			if binding == "" {
				writeJSON(w, 409, map[string]string{"error": "BACKUP_SCHEDULE_STORAGE_UNAVAILABLE"})
				return
			}
		} else if q.MountID != "" {
			if !recoveryMountRE.MatchString(q.MountID) {
				invalid()
				return
			}
			data, err := recoveryStorageCall(r.Context(), "bind-ubr", q.MountID, "", nil)
			binding = strings.TrimSpace(string(data))
			if err != nil || !recoveryMountRE.MatchString(binding) {
				writeJSON(w, 409, map[string]string{"error": "BACKUP_SCHEDULE_STORAGE_UNAVAILABLE"})
				return
			}
		}
		row := ub.Schedule{RemoteOnly: q.RemoteOnly, Profile: p, Full: q.Full, Key: q.Key, Calendar: q.Calendar, Hours: q.Hours, Keep: q.Keep, StorageBinding: binding, State: "disabled", Archives: []ub.ScheduledArchive{}}
		// Explicit opt-in; save once under the existing schedule lock. No run-now.
		if q.EnableNow {
			now := time.Now().UTC()
			if now.Year() < 2024 {
				invalid()
				return
			}
			row.Enabled = true
			row.State = "scheduled"
			row.Next = row.NextRun(now)
		}
		rows = append(rows, row)
	} else {
		if at < 0 {
			invalid()
			return
		}
		v := &rows[at]
		switch q.Operation {
		case "run-now":
			now := time.Now().UTC()
			if !v.Enabled || (v.State != "scheduled" && v.State != "verified") || len(v.Archives) > v.Keep || now.Year() < 2024 {
				invalid()
				return
			}
			// A persisted reservation from an interrupted process must be reviewed
			// by the normal ticker, not silently bypassed by a manual run.
			for _, row := range rows {
				if row.State == "running" {
					invalid()
					return
				}
			}
			job, failure := s.startScheduledLocked(now, acquire, rows, at)
			if failure != "" {
				writeJSON(w, 409, map[string]string{"error": failure})
				return
			}
			writeJSON(w, 202, job)
			return
		case "edit":
			if v.State == "running" || v.State == "interrupted" || !q.Calendar.Valid(q.Hours) {
				invalid()
				return
			}
			v.Hours = q.Hours
			v.Calendar = q.Calendar
			if v.Enabled {
				v.Next = v.NextRun(time.Now())
			} else {
				v.Next = time.Time{}
			}
		case "delete":
			rows = append(rows[:at], rows[at+1:]...)
		case "disable":
			v.Enabled = false
			if v.State != "running" && v.State != "interrupted" {
				v.State = "disabled"
			}
		case "enable":
			if v.Enabled || v.State == "running" || v.State == "interrupted" || len(v.Archives) > v.Keep {
				invalid()
				return
			}
			v.Enabled = true
			v.State = "scheduled"
			v.Next = v.NextRun(time.Now())
		}
	}
	if e = s.store.SaveSchedules(rows); e != nil {
		s.scheduleFault = true
		writeJSON(w, 409, map[string]string{"error": "BACKUP_SCHEDULE_SAVE_FAILED"})
		return
	}
	writeJSON(w, 200, map[string]any{"schedules": scheduleViews(rows)})
}

func recordScheduleRun(v *ub.Schedule, state, archive string) {
	v.History = append(v.History, ub.ScheduleRun{At: v.Last, State: state, Archive: archive})
	if len(v.History) > ub.MaxScheduleHistory {
		v.History = v.History[len(v.History)-ub.MaxScheduleHistory:]
	}
}

// One tick starts at most one job. All backup mutations share s.cancel.
// The reservation is durable before capture. A process exit never replays it.
func (s *universalBackupService) scheduleTick(now time.Time, acquire func() (func(), error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil || s.scheduleFault || now.Year() < 2024 {
		return
	}
	rows, e := s.store.LoadSchedules()
	if e != nil {
		return
	}
	for i := range rows {
		if rows[i].State == "running" {
			rows[i].Enabled = false
			rows[i].State = "interrupted"
			recordScheduleRun(&rows[i], "interrupted", "")
			if s.store.SaveSchedules(rows) != nil {
				s.scheduleFault = true
				return
			}
		}
	}
	for i := range rows {
		v := &rows[i]
		if !v.Enabled || now.Before(v.Next) {
			continue
		}
		_, _ = s.startScheduledLocked(now, acquire, rows, i)
		return
	}
}

// Both the ticker and the authorized run-now action reserve the same job.
// Caller holds s.mu, owns the loaded rows, and has checked admission/state.
// A manual start resets the next due time just like a timed start.
func (s *universalBackupService) startScheduledLocked(now time.Time, acquire func() (func(), error), rows []ub.Schedule, i int) (universalBackupJob, string) {
	release, e := acquire()
	if e != nil || release == nil {
		return universalBackupJob{}, "BACKUP_SCHEDULE_LEASE_UNAVAILABLE"
	}
	var random [16]byte
	if _, e = rand.Read(random[:]); e != nil {
		release()
		return universalBackupJob{}, "BACKUP_SCHEDULE_JOB_UNAVAILABLE"
	}
	v := &rows[i]
	v.State = "running"
	v.Last = now.UTC()
	v.Next = v.NextRun(now)
	if s.store.SaveSchedules(rows) != nil {
		s.scheduleFault = true
		release()
		return universalBackupJob{}, "BACKUP_SCHEDULE_SAVE_FAILED"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	s.cancel = cancel
	s.preview = nil
	s.migration = nil
	s.job = universalBackupJob{ID: hex.EncodeToString(random[:]), Kind: "scheduled-capture", State: "running"}
	job := s.job
	go s.runScheduled(ctx, cancel, release, rows, i)
	return job, ""
}
func (s *universalBackupService) runScheduled(ctx context.Context, cancel context.CancelFunc, release func(), rows []ub.Schedule, i int) {
	defer cancel()
	defer release()
	v := &rows[i]
	progress := func(n int, b int64) { s.mu.Lock(); s.job.Entries = n; s.job.Bytes = b; s.mu.Unlock() }
	// Old rules remain readable. All new scheduled captures use Entware data only.
	var result ub.Result
	var full ub.FullArchiveResult
	var e error
	if v.Full != nil {
		full, e = s.store.FullCaptureRFF(ctx, v.Key, func(_ string, n int, b int64) { progress(n, b) },
			ub.RFFOptions{Profile: v.Full.Compression, Encrypted: v.Full.Encrypted})
		result.Archive, result.SHA256, result.Files, result.Bytes = full.Archive, full.SHA256, full.Entries, full.Bytes
	} else {
		result, e = s.store.CaptureEncrypted(ctx, v.Profile.Paths, v.Key, progress)
	}
	state := "failed"
	if e == nil {
		// Record the verified archive before export or retirement. A crash here
		// leaves an interrupted reservation, not an automatic replay or deletion.
		v.Archives = append(v.Archives, ub.ScheduledArchive{Name: result.Archive.Name, SHA256: result.SHA256})
		e = s.store.SaveSchedules(rows)
		if e == nil && result.Skipped > 0 {
			state = "partial"
		} else if e == nil {
			e = ctx.Err()
			if e == nil && v.StorageBinding != "" {
				e = s.exportBoundSchedule(ctx, v.StorageBinding, result)
				if e == nil {
					v.Archives[len(v.Archives)-1].Remote = true
					e = s.store.SaveSchedules(rows)
					if e == nil && v.RemoteOnly {
						e = s.store.RetireScheduled(ctx, v.Archives[len(v.Archives)-1], v.Key)
					}
				}
			}
			if e == nil && v.MountID != "" {
				copyArchive := s.export
				if s.scheduleExport != nil {
					copyArchive = s.scheduleExport
				}
				_, e = copyArchive(ctx, universalBackupRequest{Name: result.Archive.Name, Key: v.Key, MountID: v.MountID})
			}
			if e == nil {
				// Never retire a manual archive, a partial successor, or an archive
				// whose contents changed. Only recorded publications can retire remotely.
				for len(v.Archives) > v.Keep {
					if e = ctx.Err(); e != nil {
						break
					}
					old := v.Archives[0]
					if old.Remote {
						e = s.retireBoundSchedule(ctx, v.StorageBinding, old)
						if e != nil {
							break
						}
					}
					e = s.store.RetireScheduled(ctx, old, v.Key)
					if e != nil {
						break
					}
					v.Archives = v.Archives[1:]
					if e = s.store.SaveSchedules(rows); e != nil {
						break
					}
				}
				if e == nil && ctx.Err() == nil {
					state = "verified"
				}
			}
		}
	}
	recordScheduleRun(v, state, result.Archive.Name)
	v.State = state
	v.Enabled = state == "verified"
	saveErr := s.store.SaveSchedules(rows)
	if saveErr != nil {
		state = "interrupted"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = nil
	if saveErr != nil {
		s.scheduleFault = true
	}
	s.job.State = state
	if state == "partial" {
		s.job.State = "verified_partial"
	}
	if result.Archive.Name != "" {
		s.job.Entries = result.Files
		s.job.Bytes = result.Bytes
		if v.Full != nil {
			s.job.Full = &full
		} else {
			s.job.Result = &result
		}
	}
	if state != "verified" {
		s.job.Error = "BACKUP_SCHEDULE_REVIEW_REQUIRED"
	}
}
func startUniversalBackupSchedules() {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for now := range ticker.C {
			universalBackup.scheduleTick(now, acquireAdminPackageMutation)
		}
	}()
}

func (s *universalBackupService) exportBoundSchedule(ctx context.Context, binding string, result ub.Result) error {
	open := s.store.Open
	if ub.IsFullArchive(result.Archive.Name) {
		open = s.store.FullOpen
	}
	file, err := open(result.Archive.Name)
	if err != nil {
		return err
	}
	defer file.Close()
	profile, err := s.nativeProfile(binding, true)
	if err == nil {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		return s.publishNative(ctx, profile, result.Archive.Name, result.SHA256, info.Size(), file)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	data, err := recoveryStorageCall(ctx, "resolve-ubr", binding, "", nil)
	mount := strings.TrimSpace(string(data))
	if err != nil || !recoveryMountRE.MatchString(mount) {
		return errUniversalExport
	}
	return exportVerifiedArchiveBound(ctx, mount, result.Archive.Name, result.SHA256, binding, file)
}

func (s *universalBackupService) retireBoundSchedule(ctx context.Context, binding string, old ub.ScheduledArchive) error {
	if !old.Remote || !recoveryMountRE.MatchString(binding) {
		return errUniversalExport
	}
	profile, err := s.nativeProfile(binding, true)
	if err == nil {
		return s.withNativeProfile(ctx, profile, func(share *nativeBackupShare) error { return share.retire(ctx, binding, old) })
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	data, err := recoveryStorageCall(ctx, "resolve-ubr", binding, "", nil)
	mount := strings.TrimSpace(string(data))
	if err != nil || !recoveryMountRE.MatchString(mount) {
		return errUniversalExport
	}
	select {
	case recoveryStorageSlot <- struct{}{}:
	default:
		return errUniversalExport
	}
	defer func() { <-recoveryStorageSlot }()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := safety.CommandContext(ctx, exe, "--recovery-storage-worker", "retire-ubr", mount, old.Name, old.SHA256, binding)
	if err != nil {
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = io.Discard
	output := &recoveryLimitedOutput{max: 128}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil || strings.TrimSpace(output.b.String()) != old.SHA256 {
		return errUniversalExport
	}
	return nil
}

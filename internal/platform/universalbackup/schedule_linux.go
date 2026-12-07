//go:build linux

package universalbackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const MaxSchedules = 4
const MaxScheduleHistory = 8

func ProfileDigest(p Profile) string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var scheduleDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

type ScheduledArchive struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}
type ScheduleRun struct {
	At      time.Time `json:"at"`
	State   string    `json:"state"`
	Archive string    `json:"archive,omitempty"`
}
type Schedule struct {
	Profile      Profile            `json:"profile"`
	Key          string             `json:"key"`
	Hours        int                `json:"hours"`
	Keep         int                `json:"keep"`
	NativeConfig bool               `json:"native_config,omitempty"`
	History      []ScheduleRun      `json:"history,omitempty"`
	MountID      string             `json:"mount_id,omitempty"`
	Enabled      bool               `json:"enabled"`
	Next         time.Time          `json:"next"`
	Last         time.Time          `json:"last"`
	State        string             `json:"state"`
	Archives     []ScheduledArchive `json:"archives"`
}

func (s Store) validateSchedules(rows []Schedule) error {
	if len(rows) > MaxSchedules {
		return ErrLimit
	}
	seen := map[string]bool{}
	allArchives := map[string]bool{}
	for _, r := range rows {
		p, e := s.validate(r.Profile)
		if e != nil || p.Name != r.Profile.Name || len(p.Paths) != len(r.Profile.Paths) || seen[p.ID] || !ValidKey(r.Key) || r.Hours < 1 || r.Hours > 168 || r.Keep < 1 || r.Keep > 3 || len(r.Archives) > r.Keep+1 || len(r.History) > MaxScheduleHistory || (r.MountID != "" && !scheduleDigest.MatchString(r.MountID)) {
			return ErrStorage
		}
		for i, v := range p.Paths {
			if v != r.Profile.Paths[i] {
				return ErrStorage
			}
		}
		switch r.State {
		case "disabled", "scheduled", "running", "verified", "failed", "partial", "interrupted":
		default:
			return ErrStorage
		}
		if r.State == "running" && r.Last.IsZero() {
			return ErrStorage
		}
		if r.Enabled && (r.Next.IsZero() || (r.State != "scheduled" && r.State != "verified" && r.State != "running") || (r.State != "running" && len(r.Archives) > r.Keep)) {
			return ErrStorage
		}
		seen[p.ID] = true
		for _, h := range r.History {
			if h.At.IsZero() || (h.State != "verified" && h.State != "failed" && h.State != "partial" && h.State != "interrupted") || (h.Archive != "" && (!validArchive.MatchString(h.Archive) || !Encrypted(h.Archive))) {
				return ErrStorage
			}
		}
		for _, a := range r.Archives {
			if !validArchive.MatchString(a.Name) || !Encrypted(a.Name) || !scheduleDigest.MatchString(a.SHA256) || allArchives[a.Name] {
				return ErrStorage
			}
			allArchives[a.Name] = true
		}
	}
	return nil
}

// The schedule file is in the existing excluded, owner-only backup directory.
// Keys are persisted intentionally for unattended encrypted capture; the caller
// must obtain explicit consent. Never return this structure through an API.
func (s Store) LoadSchedules() ([]Schedule, error) {
	d, e := s.dir(false)
	if os.IsNotExist(e) {
		return []Schedule{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	f, e := privateFile(d, "schedules.json")
	if os.IsNotExist(e) {
		return []Schedule{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 256<<10+1))
	defer clear(b)
	var rows []Schedule
	if e != nil || len(b) > 256<<10 || json.Unmarshal(b, &rows) != nil || s.validateSchedules(rows) != nil {
		return nil, ErrStorage
	}
	return rows, nil
}

// Caller serializes schedule mutations with all other backup operations.
func (s Store) SaveSchedules(rows []Schedule) error {
	if e := s.validateSchedules(rows); e != nil {
		return e
	}
	d, e := s.dir(true)
	if e != nil {
		return e
	}
	defer d.Close()
	if f, e := privateFile(d, "schedules.json"); e == nil {
		f.Close()
	} else if !os.IsNotExist(e) {
		return e
	}
	b, e := json.Marshal(rows)
	if e != nil {
		return e
	}
	defer clear(b)
	f, e := os.CreateTemp(fdPath(d), ".schedules-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = writeFull(f, b); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), filepath.Join(fdPath(d), "schedules.json")); e != nil {
		return e
	}
	return d.Sync()
}

// RetireScheduled is called only after a successor has been fully verified and
// any requested external copy has succeeded. Recheck content and the directory
// entry's identity using the same private directory descriptor. As with other
// store operations, callers serialize managed writes; privileged writers outside
// RouterForge must not modify the store concurrently.
func (s Store) RetireScheduled(ctx context.Context, old ScheduledArchive, key string) error {
	if !Encrypted(old.Name) || !scheduleDigest.MatchString(old.SHA256) || !ValidKey(key) {
		return ErrStorage
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	d, e := s.dir(false)
	if e != nil {
		return e
	}
	defer d.Close()
	f, e := privateFile(d, old.Name)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return e
	}
	actual, e := verifyFile(ctx, f, old.Name, key)
	if e != nil {
		return e
	}
	if actual.SHA256 != old.SHA256 {
		return ErrStorage
	}
	current, e := privateFile(d, old.Name)
	if e != nil {
		return e
	}
	defer current.Close()
	st, e := current.Stat()
	if e != nil || !same(before, st) {
		return ErrStorage
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = os.Remove(filepath.Join(fdPath(d), old.Name)); e != nil {
		return e
	}
	return d.Sync()
}

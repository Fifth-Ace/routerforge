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
	"strings"
	"time"
	_ "time/tzdata"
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
	Remote bool   `json:"remote,omitempty"`
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}
type ScheduleRun struct {
	At      time.Time `json:"at"`
	State   string    `json:"state"`
	Archive string    `json:"archive,omitempty"`
}

// CalendarSchedule is a wall-clock recurrence in a named IANA time zone.
type CalendarSchedule struct {
	Mode    string        `json:"mode"`
	Time    string        `json:"time"`
	Zone    string        `json:"zone"`
	Weekday *time.Weekday `json:"weekday,omitempty"`
}

func (c *CalendarSchedule) clock() (time.Time, *time.Location, error) {
	if c == nil || (c.Mode != "daily" && c.Mode != "weekly") ||
		(c.Mode == "weekly" && (c.Weekday == nil || *c.Weekday < time.Sunday || *c.Weekday > time.Saturday)) ||
		(c.Mode == "daily" && c.Weekday != nil) || c.Zone == "" || c.Zone == "Local" {
		return time.Time{}, nil, ErrStorage
	}
	clock, err := time.Parse("15:04", c.Time)
	if err != nil || len(c.Time) != 5 {
		return time.Time{}, nil, ErrStorage
	}
	location, err := time.LoadLocation(c.Zone)
	if err != nil {
		return time.Time{}, nil, ErrStorage
	}
	return clock, location, nil
}

func (c *CalendarSchedule) Valid(hours int) bool {
	if c == nil {
		return hours >= 1 && hours <= 168
	}
	_, _, err := c.clock()
	return hours == 0 && err == nil
}

// NextRun retains elapsed intervals for old rules. Calendar rules skip a wall
// time that does not exist and run once at the earlier instant of a DST fold.
func (s Schedule) NextRun(after time.Time) time.Time {
	if s.Calendar == nil {
		return after.UTC().Add(time.Duration(s.Hours) * time.Hour)
	}
	clock, zone, err := s.Calendar.clock()
	if err != nil {
		return time.Time{}
	}
	local := after.In(zone)
	today := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, time.UTC)
	for day := 0; day <= 14; day++ {
		wall := today.AddDate(0, 0, day)
		if s.Calendar.Weekday != nil && wall.Weekday() != *s.Calendar.Weekday {
			continue
		}
		var earliest time.Time
		for delta := -24; delta <= 24; delta += 6 {
			_, offset := wall.Add(time.Duration(delta) * time.Hour).In(zone).Zone()
			candidate := wall.Add(-time.Duration(offset) * time.Second)
			actual := candidate.In(zone)
			if actual.Year() != wall.Year() || actual.YearDay() != wall.YearDay() ||
				actual.Hour() != wall.Hour() || actual.Minute() != wall.Minute() {
				continue
			}
			if earliest.IsZero() || candidate.Before(earliest) {
				earliest = candidate
			}
		}
		if earliest.After(after) {
			return earliest
		}
	}
	return time.Time{}
}

// FullSchedule selects file-wise RFF capture of the whole Entware root.
type FullSchedule struct {
	Compression string `json:"compression"`
	Encrypted   bool   `json:"encrypted"`
}

func (f *FullSchedule) Valid(key string) bool {
	return f != nil && (f.Compression == "fast" || f.Compression == "balanced" || f.Compression == "maximum") &&
		((f.Encrypted && ValidKey(key)) || (!f.Encrypted && key == ""))
}

func (f *FullSchedule) KeepAllowed(keep int) bool {
	return keep >= 1 && ((f == nil && keep <= 3) || (f != nil && keep <= 30))
}

type Schedule struct {
	RemoteOnly     bool               `json:"remote_only,omitempty"`
	Full           *FullSchedule      `json:"full,omitempty"`
	Calendar       *CalendarSchedule  `json:"calendar,omitempty"`
	Profile        Profile            `json:"profile"`
	Key            string             `json:"key"`
	Hours          int                `json:"hours"`
	Keep           int                `json:"keep"`
	NativeConfig   bool               `json:"native_config,omitempty"`
	History        []ScheduleRun      `json:"history,omitempty"`
	StorageBinding string             `json:"storage_binding,omitempty"`
	MountID        string             `json:"mount_id,omitempty"`
	Enabled        bool               `json:"enabled"`
	Next           time.Time          `json:"next"`
	Last           time.Time          `json:"last"`
	State          string             `json:"state"`
	Archives       []ScheduledArchive `json:"archives"`
}

func (s Store) validateSchedules(rows []Schedule) error {
	if len(rows) > MaxSchedules {
		return ErrLimit
	}
	seen := map[string]bool{}
	allArchives := map[string]bool{}
	for _, r := range rows {
		p := r.Profile
		if r.Full == nil {
			checked, err := s.validate(p)
			if err != nil || checked.Name != p.Name || len(checked.Paths) != len(p.Paths) || !ValidKey(r.Key) {
				return ErrStorage
			}
			for i, path := range checked.Paths {
				if path != p.Paths[i] {
					return ErrStorage
				}
			}
		} else if !r.Full.Valid(r.Key) || r.NativeConfig || r.MountID != "" || len(p.Paths) != 0 ||
			!validProfile.MatchString(p.ID) || p.Name == "" || len(p.Name) > 120 || strings.TrimSpace(p.Name) != p.Name ||
			strings.ContainsAny(p.Name, "\x00\r\n") {
			return ErrStorage
		}
		archiveAllowed := func(name string) bool {
			if r.Full != nil {
				return IsFullArchive(name)
			}
			return validArchive.MatchString(name) && Encrypted(name)
		}
		if (r.RemoteOnly && r.StorageBinding == "") || seen[p.ID] || !r.Calendar.Valid(r.Hours) || !r.Full.KeepAllowed(r.Keep) || len(r.Archives) > r.Keep+1 || len(r.History) > MaxScheduleHistory || (r.MountID != "" && !scheduleDigest.MatchString(r.MountID)) || (r.StorageBinding != "" && (r.MountID != "" || !scheduleDigest.MatchString(r.StorageBinding))) {
			return ErrStorage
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
			if h.At.IsZero() || (h.State != "verified" && h.State != "failed" && h.State != "partial" && h.State != "interrupted") || (h.Archive != "" && !archiveAllowed(h.Archive)) {
				return ErrStorage
			}
		}
		for _, a := range r.Archives {
			if (a.Remote && r.StorageBinding == "") || !archiveAllowed(a.Name) || !scheduleDigest.MatchString(a.SHA256) || allArchives[a.Name] {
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
	full := IsFullArchive(old.Name)
	if (!full && (!Encrypted(old.Name) || !ValidKey(key))) || !scheduleDigest.MatchString(old.SHA256) {
		return ErrStorage
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	open := s.dir
	if full {
		open = s.fullDir
	}
	d, e := open(false)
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
	var digest string
	if full {
		budget, err := fullBudget()
		if err != nil {
			return err
		}
		verified, err := FullVerify(ctx, f, key, budget, nil)
		if err != nil {
			return err
		}
		digest = verified.SHA256
	} else {
		verified, err := verifyFile(ctx, f, old.Name, key)
		if err != nil {
			return err
		}
		digest = verified.SHA256
	}
	if digest != old.SHA256 {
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

//go:build linux

package apptransaction

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

const opkgDatabasePath = "/opt/lib/opkg/status"
const opkgDatabaseLimit = 8 << 20

var opkgPackageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]{0,255}$`)
var ErrPackagePrecheck = errors.New("OPKG package precheck failed")

// OPKG can configure an unrelated unpacked package during any install. Inspect
// the existing status database before downloading or mutating, including
// third-party records. Never edit it, run configure, or remove a lock here.
func pendingOPKGPackages(raw string) ([]string, error) {
	pending := make(map[string]bool)
	records := 0
	for _, block := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var name, status string
		var seenName, seenStatus bool
		for _, line := range strings.Split(block, "\n") {
			key, value, ok := strings.Cut(line, ": ")
			if !ok {
				continue
			}
			switch key {
			case "Package":
				if seenName {
					return nil, errors.New("duplicate OPKG Package field")
				}
				seenName = true
				name = strings.TrimSpace(value)
			case "Status":
				if seenStatus {
					return nil, errors.New("duplicate OPKG Status field")
				}
				seenStatus = true
				status = strings.TrimSpace(value)
			}
		}
		if !opkgPackageName.MatchString(name) || len(strings.Fields(status)) != 3 {
			return nil, errors.New("invalid OPKG database record")
		}
		records++
		state := strings.Fields(status)[2]
		switch state {
		case "installed", "not-installed", "config-files":
		case "unpacked", "half-configured", "half-installed", "post-inst-failed", "removal-failed":
			pending[name+":"+state] = true
		default:
			return nil, errors.New("unknown OPKG package state")
		}
	}
	if records == 0 {
		return nil, errors.New("empty OPKG status database")
	}
	out := make([]string, 0, len(pending))
	for name := range pending {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func readPendingOPKGPackages(path string) ([]string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > opkgDatabaseLimit {
		return nil, errors.New("invalid OPKG status database file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, opkgDatabaseLimit+1))
	if err != nil {
		return nil, err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || int64(len(raw)) != before.Size() || len(raw) > opkgDatabaseLimit {
		return nil, errors.New("OPKG status database changed during inspection")
	}
	return pendingOPKGPackages(string(raw))
}

func (h *simpleUpdateHooks) pendingPackages(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := h.VerifiedOPKG.checkLease(); err != nil {
		return nil, err
	}
	path := h.packageDatabase
	if path == "" {
		path = opkgDatabasePath
	}
	return readPendingOPKGPackages(path)
}

func (h *simpleUpdateHooks) requireNoPending(ctx context.Context) error {
	pending, err := h.pendingPackages(ctx)
	if err != nil {
		return fmt.Errorf("%w: OPKG_STATUS_PRECHECK_FAILED: %v", ErrPackagePrecheck, err)
	}
	if len(pending) > 0 {
		return fmt.Errorf("%w: OPKG_PENDING_PACKAGES: %s; explicit package recovery required", ErrPackagePrecheck, strings.Join(pending, ", "))
	}
	return nil
}

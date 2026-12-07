//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const MaxApplyDirectories = 64

type ApplyDirectory struct {
	Path   string `json:"path"`
	Anchor string `json:"anchor"`
	Dev    uint64 `json:"dev"`
	Ino    uint64 `json:"ino"`
}

type DirectoryPreparation struct {
	Stage   string   `json:"stage"`
	Created []string `json:"created"`
}

type directoryIdentity struct{ dev, ino uint64 }

func directoryID(f *os.File) (directoryIdentity, error) {
	st, e := f.Stat()
	if e != nil || !st.IsDir() {
		return directoryIdentity{}, ErrApplyConflict
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return directoryIdentity{}, ErrApplyConflict
	}
	return directoryIdentity{uint64(raw.Dev), uint64(raw.Ino)}, nil
}

func (s Store) applicationDir(p string) (*os.File, error) {
	if p != "opt/etc" && p != "opt/var/lib" && !allowedLivePath(p+"/rf-directory-check") {
		return nil, ErrApplyConflict
	}
	return s.safeLiveDir(filepath.Join(s.Root, strings.TrimPrefix(p, "opt/")))
}

// Find only missing application parents, rooted at an existing, verified
// directory. Never create platform roots, follow a symlink, or cross a mount.
func (s Store) missingApplyDirectories(file string) ([]ApplyDirectory, error) {
	if !allowedLivePath(file) {
		return nil, ErrApplyConflict
	}
	base := "opt/etc"
	if strings.HasPrefix(file, "opt/var/lib/") {
		base = "opt/var/lib"
	}
	dir := filepath.Dir(file)
	if dir == base || !within(base, dir) {
		return nil, ErrApplyConflict
	}
	anchor := base
	f, e := s.applicationDir(anchor)
	if e != nil {
		return nil, e
	}
	identity, e := directoryID(f)
	f.Close()
	if e != nil {
		return nil, e
	}
	missing := []ApplyDirectory{}
	current := base
	for _, part := range strings.Split(strings.TrimPrefix(dir, base+"/"), "/") {
		current = filepath.Join(current, part)
		if !allowedLivePath(current + "/rf-directory-check") {
			return nil, ErrApplyConflict
		}
		if len(missing) == 0 {
			f, e := s.applicationDir(current)
			if e == nil {
				identity, e = directoryID(f)
				f.Close()
				if e != nil {
					return nil, e
				}
				anchor = current
				continue
			}
			if !errors.Is(e, syscall.ENOENT) {
				return nil, e
			}
		}
		missing = append(missing, ApplyDirectory{current, anchor, identity.dev, identity.ino})
		if len(missing) > MaxApplyDirectories {
			return nil, ErrLimit
		}
	}
	return missing, nil
}

func canPrepareDirectories(p ApplyPlan) bool {
	if len(p.Directories) == 0 || len(p.Conflicts) == 0 || len(p.Files) == 0 {
		return false
	}
	for _, c := range p.Conflicts {
		if c.Reason != "MISSING_PARENT_PREPARATION" {
			return false
		}
	}
	return true
}

// Prepare only directories from the exact blocked preview. This is deliberately
// NOT part of the file rollback transaction: empty directories remain on error,
// cancellation or rollback. We never remove a directory that another process
// may have populated. A new preview is required before any file is applied.
func (s Store) PrepareApplyDirectories(ctx context.Context, stage, digest string, progress Progress) (DirectoryPreparation, error) {
	result := DirectoryPreparation{Stage: stage, Created: []string{}}
	if !validDigest(digest) {
		return result, ErrApplyConflict
	}
	d, e := s.dir(false)
	if e != nil {
		return result, e
	}
	defer d.Close()
	if e = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return result, ErrApplyConflict
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	journals, e := s.ApplyJournals()
	if e != nil {
		return result, e
	}
	for _, j := range journals {
		if j.State != "committed" && j.State != "rolled_back" {
			return result, ErrApplyRecovery
		}
	}
	if len(journals) >= maxApplyJournals {
		return result, ErrLimit
	}
	plan, e := s.PreviewApply(ctx, stage)
	if !errors.Is(e, ErrApplyConflict) || !canPrepareDirectories(plan) || plan.Digest != digest {
		return result, ErrApplyConflict
	}
	created := map[string]directoryIdentity{}
	for _, row := range plan.Directories {
		if e = ctx.Err(); e != nil {
			return result, e
		}
		anchor, e := s.applicationDir(row.Anchor)
		if e != nil {
			return result, e
		}
		actual, e := directoryID(anchor)
		anchor.Close()
		if e != nil || actual != (directoryIdentity{row.Dev, row.Ino}) {
			return result, ErrApplyConflict
		}
		parentPath := filepath.Dir(row.Path)
		expected := actual
		if parentPath != row.Anchor {
			var ok bool
			expected, ok = created[parentPath]
			if !ok {
				return result, ErrApplyConflict
			}
		}
		parent, e := s.applicationDir(parentPath)
		if e != nil {
			return result, e
		}
		id, e := directoryID(parent)
		if e != nil || id != expected {
			parent.Close()
			return result, ErrApplyConflict
		}
		// mkdirat is exclusive: an external writer creating the same name
		// wins; no existing directory is ever changed or removed.
		e = syscall.Mkdirat(int(parent.Fd()), filepath.Base(row.Path), 0700)
		if e != nil {
			parent.Close()
			return result, e
		}
		result.Created = append(result.Created, row.Path)
		child, e := s.applicationDir(row.Path)
		if e != nil {
			parent.Close()
			return result, e
		}
		st, e := child.Stat()
		if e != nil || st.Mode().Perm() != 0700 || st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			child.Close()
			parent.Close()
			return result, ErrApplyConflict
		}
		id, e = directoryID(child)
		if e == nil {
			e = child.Sync()
		}
		child.Close()
		if e == nil {
			e = parent.Sync()
		}
		parent.Close()
		if e != nil {
			return result, e
		}
		created[row.Path] = id
		if progress != nil {
			progress(len(result.Created), 0)
		}
	}
	return result, ctx.Err()
}

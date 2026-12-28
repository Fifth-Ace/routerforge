//go:build linux

package universalbackup

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// currentLinkEntry records link topology before offline OPKG runs. OPKG may
// execute package scripts against the staged tree; links from the captured
// Entware environment remain authoritative for the recovery operation.
type currentLinkEntry struct {
	Path, Target string
	Hard         bool
	UID, GID     uint32
	Mtime        time.Time
	Attrs        map[string][]byte
}

func currentLinkManifest(root *os.File, mount string) ([]currentLinkEntry, error) {
	if root == nil || mount == "" {
		return nil, ErrOffline
	}
	opt, err := openAt(root, "opt")
	if err != nil {
		return nil, err
	}
	defer opt.Close()
	seen := map[uint64]string{}
	var out []currentLinkEntry
	var walk func(*os.File, string, int) error
	walk = func(parent *os.File, rel string, depth int) error {
		if depth > 128 || len(out) > MaxEntries {
			return ErrLimit
		}
		names, err := offlineList(parent, MaxEntries)
		if err != nil {
			return err
		}
		for _, name := range names {
			f, err := openAt(parent, name)
			if err != nil {
				return err
			}
			raw, err := workerRaw(f)
			if err != nil {
				f.Close()
				return err
			}
			id, err := mountID(f)
			if err != nil || id != mount {
				f.Close()
				return ErrOffline
			}
			path := filepath.Join(rel, name)
			kind := raw.Mode & syscall.S_IFMT
			switch kind {
			case syscall.S_IFLNK:
				linkPath := filepath.Join(fdPath(parent), name)
				target, err := os.Readlink(linkPath)
				attrs, attrErr := workerReadAttrs(linkPath, true)
				f.Close()
				if err != nil || attrErr != nil {
					return fmt.Errorf("read captured link %q: %w", path, ErrOffline)
				}
				out = append(out, currentLinkEntry{Path: path, Target: target, UID: raw.Uid, GID: raw.Gid, Mtime: time.Unix(raw.Mtim.Sec, raw.Mtim.Nsec), Attrs: attrs})
			case syscall.S_IFREG:
				if raw.Nlink > 1 {
					if first, ok := seen[uint64(raw.Ino)]; ok {
						out = append(out, currentLinkEntry{Path: path, Target: first, Hard: true})
					} else {
						seen[uint64(raw.Ino)] = path
					}
				}
				f.Close()
			case syscall.S_IFDIR:
				next, err := os.Open(fdPath(f))
				f.Close()
				if err != nil {
					return err
				}
				if err = walk(next, path, depth+1); err != nil {
					next.Close()
					return err
				}
				next.Close()
			default:
				f.Close()
			}
		}
		return nil
	}
	if err = walk(opt, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

func currentRemoveLinkIfNeeded(parent *os.File, leaf, mount string) error {
	f, err := openAt(parent, leaf)
	if err != nil {
		if os.IsNotExist(err) || err == unix.ENOENT {
			return nil
		}
		return err
	}
	raw, err := workerRaw(f)
	id, idErr := mountID(f)
	f.Close()
	if err != nil || idErr != nil || id != mount {
		return ErrOffline
	}
	if raw.Mode&syscall.S_IFMT == syscall.S_IFDIR {
		return fmt.Errorf("refusing to replace directory link path %q: %w", leaf, ErrOffline)
	}
	return unix.Unlinkat(int(parent.Fd()), leaf, 0)
}

func currentApplyLinkMetadata(parent *os.File, leaf string, entry currentLinkEntry) error {
	if err := unix.Fchownat(int(parent.Fd()), leaf, int(entry.UID), int(entry.GID), unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	ts := unix.NsecToTimespec(entry.Mtime.UnixNano())
	if err := unix.UtimesNanoAt(int(parent.Fd()), leaf, []unix.Timespec{{Nsec: unix.UTIME_OMIT}, ts}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	for name, value := range entry.Attrs {
		if err := unix.Lsetxattr(filepath.Join(fdPath(parent), leaf), name, value, 0); err != nil {
			return err
		}
	}
	return nil
}

// currentRestoreLinkManifest repairs only links that OPKG removed or replaced.
// It never follows a link parent and never replaces a directory or copies a
// linked target into a regular file.
func currentRestoreLinkManifest(root *os.File, mount string, entries []currentLinkEntry) error {
	for _, entry := range entries {
		parent, leaf, err := workerParent(root, filepath.Join("opt", entry.Path), mount)
		if err != nil {
			return err
		}
		if entry.Hard {
			targetParent, targetLeaf, err := workerParent(root, filepath.Join("opt", entry.Target), mount)
			if err != nil {
				parent.Close()
				return err
			}
			target, err := openAt(targetParent, targetLeaf)
			if err != nil {
				targetParent.Close()
				parent.Close()
				return err
			}
			targetRaw, err := workerRaw(target)
			if err != nil || targetRaw.Mode&syscall.S_IFMT != syscall.S_IFREG {
				target.Close()
				targetParent.Close()
				parent.Close()
				return ErrOffline
			}
			target.Close()
			current, openErr := openAt(parent, leaf)
			if openErr == nil {
				currentRaw, statErr := workerRaw(current)
				current.Close()
				if statErr != nil {
					targetParent.Close()
					parent.Close()
					return statErr
				}
				if currentRaw.Mode&syscall.S_IFMT == syscall.S_IFREG {
					targetNow, targetErr := openAt(targetParent, targetLeaf)
					if targetErr == nil {
						targetNowRaw, rawErr := workerRaw(targetNow)
						targetNow.Close()
						if rawErr == nil && currentRaw.Ino == targetNowRaw.Ino {
							targetParent.Close()
							parent.Close()
							continue
						}
					}
				}
				if err = currentRemoveLinkIfNeeded(parent, leaf, mount); err != nil {
					targetParent.Close()
					parent.Close()
					return err
				}
			} else if !os.IsNotExist(openErr) && openErr != unix.ENOENT {
				targetParent.Close()
				parent.Close()
				return openErr
			}
			err = unix.Linkat(int(targetParent.Fd()), targetLeaf, int(parent.Fd()), leaf, 0)
			targetParent.Close()
			parent.Close()
			if err != nil {
				return err
			}
			continue
		}
		linkPath := filepath.Join(fdPath(parent), leaf)
		current, openErr := openAt(parent, leaf)
		if openErr == nil {
			currentRaw, statErr := workerRaw(current)
			current.Close()
			if statErr != nil {
				parent.Close()
				return statErr
			}
			if currentRaw.Mode&syscall.S_IFMT == syscall.S_IFLNK {
				got, readErr := os.Readlink(linkPath)
				if readErr == nil && got == entry.Target {
					err = currentApplyLinkMetadata(parent, leaf, entry)
					parent.Close()
					if err != nil {
						return err
					}
					continue
				}
			}
			if err = currentRemoveLinkIfNeeded(parent, leaf, mount); err != nil {
				parent.Close()
				return err
			}
		} else if !os.IsNotExist(openErr) && openErr != unix.ENOENT {
			parent.Close()
			return openErr
		}
		if err = unix.Symlinkat(entry.Target, int(parent.Fd()), leaf); err == nil {
			err = currentApplyLinkMetadata(parent, leaf, entry)
		}
		parent.Close()
		if err != nil {
			return err
		}
	}
	return root.Sync()
}

// currentValidateEntwareBase checks the minimum executable contract before a
// staged tree can be activated. It intentionally does not require every
// optional applet or third-party service; the shell and OPKG are the base
// environment needed to start Entware safely.
func currentValidateEntwareBase(l currentSwapLayout, root *os.File) error {
	if root == nil || root != l.stage && root != l.work {
		return ErrOffline
	}
	shell, err := currentServiceFile(l, root, "bin/sh", nil)
	if err != nil {
		return fmt.Errorf("Entware shell unavailable: %w", err)
	}
	shell.Close()
	opkg, err := currentServiceFile(l, root, "bin/opkg", nil)
	if err != nil {
		return fmt.Errorf("Entware OPKG unavailable: %w", err)
	}
	opkg.Close()
	return nil
}

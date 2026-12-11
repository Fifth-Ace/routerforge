//go:build linux

package universalbackup

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"golang.org/x/sys/unix"
)

// Read back the installed root independently of its journal. The native
// lost+found is kept, and only an explicitly omitted volatile tmp is recreated.
// A completed transaction's journal is removed so old restored versions do not
// include it in a subsequent full backup. Cleanup is itself resumable.
func finishRFFInstall(ctx context.Context, d *os.File, archive io.ReadSeeker, id, digest, key, disk string, b fb.Budget, stable func() error, progress fb.Progress) (RFFWorkerResult, error) {
	var zero RFFWorkerResult
	if !workerID.MatchString(id) || !validDigest(digest) || !ValidKey(key) {
		return zero, ErrOffline
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return zero, err
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	mount, err := mountID(d)
	if err != nil {
		return zero, err
	}
	lost, err := targetOfflineLostFound(d, mount)
	if err != nil {
		return zero, err
	}
	wrapper := ".rff-recovery-" + id
	var w *os.File
	var wrapperInode uint64
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stable(); err != nil {
			return err
		}
		n, e := targetOfflineLostFound(d, mount)
		if e != nil || n != lost {
			return ErrOffline
		}
		if w != nil {
			ino, e := offlineLocate(d, wrapper)
			if e != nil || ino != wrapperInode {
				return ErrRestorePlan
			}
		}
		return nil
	}
	if err = check(); err != nil {
		return zero, err
	}
	var plan rffWorkerPlan
	var hasComplete bool
	w, err = offlineDirAt(d, wrapper, mount, true)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return zero, err
	}
	if err == nil {
		defer w.Close()
		wrapperInode, err = offlineIno(w)
		if err != nil {
			return zero, err
		}
		plan, err = workerReadReceipt(w, "COMPLETE", key)
		if err == nil {
			hasComplete = true
			var fs syscall.Statfs_t
			if err = syscall.Fstatfs(int(d.Fd()), &fs); err != nil {
				return zero, err
			}
			v, e := offlineIno(d)
			if e != nil {
				return zero, e
			}
			wi, e := offlineIno(w)
			if e != nil {
				return zero, e
			}
			if plan.Version != 1 || plan.ID != id || plan.Digest != digest || plan.Disk != disk || plan.Filesystem != fmt.Sprint(fs.Fsid) || plan.Volume != v || plan.Wrapper != wi || plan.LostFound != lost || !validDigest(plan.Fingerprint) {
				return zero, ErrRestorePlan
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return zero, err
		}
		names, e := offlineList(w, 4)
		if e != nil {
			return zero, e
		}
		if !hasComplete && len(names) != 0 {
			return zero, ErrRestorePlan
		}
		for _, n := range names {
			switch n {
			case "READY", "INSTALL", "COMPLETE":
				p, e := workerReadReceipt(w, n, key)
				if e != nil || p != plan {
					return zero, ErrRestorePlan
				}
			case "opt":
				tree, e := offlineDirAt(w, n, mount, false)
				if e != nil {
					return zero, e
				}
				ino, e := offlineIno(tree)
				if e != nil || ino != plan.Tree {
					tree.Close()
					return zero, ErrRestorePlan
				}
				children, e := offlineList(tree, 1)
				if e == nil && len(children) == 1 && children[0] == "lost+found" {
					_, e = targetOfflineLostFound(tree, mount)
				} else if e == nil && len(children) != 0 {
					e = ErrRestorePlan
				}
				tree.Close()
				if e != nil {
					return zero, e
				}
			default:
				return zero, ErrRestorePlan
			}
		}
	}
	if _, err = archive.Seek(0, io.SeekStart); err != nil {
		return zero, err
	}
	header := make([]byte, len(rffMagic)+4)
	if _, err = io.ReadFull(archive, header); err != nil {
		return zero, err
	}
	archiveKey := key
	if string(header[:len(rffMagic)]) == rffMagic && header[len(header)-1] == 0 {
		archiveKey = ""
	}
	scan := func(visit func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
		if _, e := archive.Seek(0, io.SeekStart); e != nil {
			return FullResult{}, e
		}
		r, e := inspectRFF(ctx, archive, archiveKey, b, progress, visit)
		if e == nil && r.SHA256 != digest {
			e = ErrRestorePlan
		}
		return r, e
	}
	var root tar.Header
	omitTmp := false
	omissions := 0
	result, err := scan(func(h *tar.Header) (io.WriteCloser, error) {
		keep, err := replacementEntry(h)
		if err != nil {
			return nil, &offlinePathError{h.Name, err}
		}
		if !keep {
			omissions++
			if h.Name == "opt/tmp" {
				omitTmp = true
			}
			return nil, nil
		}
		if h.Name == "opt" {
			root = *h
		}
		return nil, nil
	})
	if err != nil {
		return zero, err
	}
	if root.Name != "opt" || root.Typeflag != tar.TypeDir {
		return zero, ErrRestorePlan
	}
	verifyTmp := func(allowPartial bool) (bool, error) {
		f, e := openAt(d, "tmp")
		if errors.Is(e, os.ErrNotExist) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		defer f.Close()
		raw, e := workerRaw(f)
		if e != nil || (raw.Mode != syscall.S_IFDIR|01777 && !(allowPartial && raw.Mode == syscall.S_IFDIR|0700)) || raw.Uid != 0 || raw.Gid != 0 {
			return false, ErrRestorePlan
		}
		m, e := mountID(f)
		if e != nil || m != mount {
			return false, ErrOffline
		}
		if e = offlineNoXattr(fdPath(f), false); e != nil {
			return false, e
		}
		names, e := offlineList(f, 0)
		if e != nil || len(names) != 0 {
			return false, ErrRestorePlan
		}
		return true, nil
	}
	verify := func() error {
		if e := check(); e != nil {
			return e
		}
		names, e := offlineList(d, b.Entries+3)
		if e != nil {
			return e
		}
		n := 0
		for _, name := range names {
			if name == "lost+found" || (name == wrapper && w != nil) {
				continue
			}
			if name == "tmp" && omitTmp {
				if _, e := verifyTmp(hasComplete); e != nil {
					return e
				}
				continue
			}
			n++
		}
		filtered := func(visit func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
			return scan(func(h *tar.Header) (io.WriteCloser, error) {
				if h.Name == "opt/lost+found" {
					return nil, nil
				}
				return visit(h)
			})
		}
		locate := func(name string) (*os.File, string, error) {
			if name == "opt" {
				p, e := os.Open(fdPath(d))
				return p, ".", e
			}
			return workerParent(d, strings.TrimPrefix(name, "opt/"), mount)
		}
		return workerCheckLocated(ctx, mount, filtered, locate, n, true, replacementEntry)
	}
	if err = verify(); err != nil {
		return zero, err
	}
	if omitTmp {
		exists, e := verifyTmp(hasComplete)
		if e != nil {
			return zero, e
		}
		if !exists {
			if err = check(); err != nil {
				return zero, err
			}
			if err = unix.Mkdirat(int(d.Fd()), "tmp", 0700); err != nil {
				return zero, err
			}
		}
		if err = check(); err != nil {
			return zero, err
		}
		if ok, e := verifyTmp(false); e != nil || !ok {
			if ok, e := verifyTmp(true); e != nil || !ok {
				return zero, ErrRestorePlan
			}
			f, e := openAt(d, "tmp")
			if e != nil {
				return zero, e
			}
			e = unix.Chmod(fdPath(f), 01777)
			if e == nil {
				var tmp *os.File
				tmp, e = os.Open(fdPath(f))
				if e == nil {
					e = tmp.Sync()
					tmp.Close()
				}
			}
			f.Close()
			if e != nil {
				return zero, e
			}
			if err = d.Sync(); err != nil {
				return zero, err
			}
		}
	}
	// Verify before deleting only the authenticated, now empty staging wrapper.
	// COMPLETE is deleted last. If interrupted after that, resume accepts only an
	// empty wrapper or no wrapper and repeats full root read-back.
	if w != nil {
		if err = check(); err != nil {
			return zero, err
		}
		if n, e := offlineLocate(w, "opt"); e != nil {
			return zero, e
		} else if n != 0 {
			t, e := offlineDirAt(w, "opt", mount, false)
			if e != nil {
				return zero, e
			}
			if n, e := offlineLocate(t, "lost+found"); e != nil {
				t.Close()
				return zero, e
			} else if n != 0 {
				if _, e = targetOfflineLostFound(t, mount); e != nil {
					t.Close()
					return zero, e
				}
				if e = unix.Unlinkat(int(t.Fd()), "lost+found", unix.AT_REMOVEDIR); e != nil {
					t.Close()
					return zero, e
				}
			}
			e = t.Sync()
			t.Close()
			if e != nil {
				return zero, e
			}
			if err = unix.Unlinkat(int(w.Fd()), "opt", unix.AT_REMOVEDIR); err != nil {
				return zero, err
			}
			if err = w.Sync(); err != nil {
				return zero, err
			}
		}
		for _, n := range []string{"READY", "INSTALL", "COMPLETE"} {
			if err = check(); err != nil {
				return zero, err
			}
			if err = unix.Unlinkat(int(w.Fd()), n, 0); err != nil && !errors.Is(err, os.ErrNotExist) {
				return zero, err
			}
			if err = w.Sync(); err != nil {
				return zero, err
			}
		}
		if err = unix.Unlinkat(int(d.Fd()), wrapper, unix.AT_REMOVEDIR); err != nil {
			return zero, err
		}
		if err = d.Sync(); err != nil {
			return zero, err
		}
		w = nil
	}
	if err = verify(); err != nil {
		return zero, err
	}
	if omitTmp {
		if ok, e := verifyTmp(false); e != nil || !ok {
			return zero, ErrRestorePlan
		}
	}
	if err = check(); err != nil {
		return zero, err
	}
	if err = unix.UtimesNanoAt(int(d.Fd()), ".", []unix.Timespec{{Nsec: unix.UTIME_OMIT}, unix.NsecToTimespec(root.ModTime.UnixNano())}, 0); err != nil {
		return zero, err
	}
	if err = d.Sync(); err != nil {
		return zero, err
	}
	raw, err := workerRaw(d)
	if err != nil || raw.Mtim.Nano() != root.ModTime.UnixNano() {
		return zero, ErrRestorePlan
	}
	if err = check(); err != nil {
		return zero, err
	}
	return RFFWorkerResult{Archive: result, Transaction: id, State: "replacement_prepared", Omissions: omissions, Destination: d.Name()}, nil
}

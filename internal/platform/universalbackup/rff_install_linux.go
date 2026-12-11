//go:build linux

package universalbackup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"golang.org/x/sys/unix"
)

// InstallRFFVolume prepares a replacement drive on an independent Linux host.
// The target must not be attached to a running Entware installation. The existing
// detached recovery mode and its physical-device checks are not relaxed.
func InstallRFFVolume(ctx context.Context, archive, volume, id, digest, key string, resume bool, progress fb.Progress) (RFFWorkerResult, error) {
	var zero RFFWorkerResult
	if !workerID.MatchString(id) || (digest != "" && !validDigest(digest)) || !ValidKey(key) {
		return zero, ErrOffline
	}
	f, err := workerArchive(archive)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	if digest == "" {
		// Compute identity from the pinned input. All subsequent scans must
		// agree with it; resume also compares the authenticated receipt.
		h := sha256.New()
		if _, err = io.Copy(h, contextReader{ctx, f}); err != nil {
			return zero, err
		}
		digest = hex.EncodeToString(h.Sum(nil))
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return zero, err
		}
	}
	d, disk, err := rffWorkerTarget(volume, f)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	if err = replacementSafeMount(d); err != nil {
		return zero, err
	}
	before, err := d.Stat()
	if err != nil {
		return zero, err
	}
	mount, err := mountID(d)
	if err != nil {
		return zero, err
	}
	stable := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		now, phys, err := rffWorkerTarget(volume, f)
		if err != nil {
			return err
		}
		defer now.Close()
		if err = replacementSafeMount(now); err != nil {
			return err
		}
		st, err := now.Stat()
		if err != nil || !os.SameFile(before, st) || phys != disk {
			return ErrOffline
		}
		m, err := mountID(now)
		if err != nil || m != mount {
			return ErrOffline
		}
		return nil
	}
	b, err := fullBudget()
	if err != nil {
		return zero, err
	}
	result, err := runRFFReplacement(ctx, d, f, id, digest, key, disk, b, resume, stable, progress)
	if err == nil {
		result.Destination = volume
	}
	return result, err
}

// Linux statfs f_flags uses bits 2, 4 and 8 for ST_NOSUID, ST_NODEV
// and ST_NOEXEC. No privileged restored object may become usable on the
// independent host during preparation, including after a partial move.
func replacementSafeMount(d *os.File) error {
	const required = 2 | 4 | 8
	var fs syscall.Statfs_t
	if err := syscall.Fstatfs(int(d.Fd()), &fs); err != nil {
		return err
	}
	if fs.Flags&required != required {
		return fmt.Errorf("replacement target must be mounted nosuid,nodev,noexec: %w", ErrOffline)
	}
	return nil
}

func runRFFReplacement(ctx context.Context, d *os.File, archive io.ReadSeeker, id, digest, key, disk string, b fb.Budget, resume bool, stable func() error, progress fb.Progress) (RFFWorkerResult, error) {
	var zero RFFWorkerResult
	if !workerID.MatchString(id) || !validDigest(digest) || !ValidKey(key) {
		return zero, ErrOffline
	}
	if !resume {
		if _, err := runRFFWorkerWithPolicy(ctx, d, archive, "stage", id, digest, key, disk, b, stable, progress, replacementEntry); err != nil {
			return zero, err
		}
	}
	mount, err := mountID(d)
	if err != nil {
		return zero, err
	}
	w, err := offlineDirAt(d, ".rff-recovery-"+id, mount, true)
	if errors.Is(err, os.ErrNotExist) && resume {
		return finishRFFInstall(ctx, d, archive, id, digest, key, disk, b, stable, progress)
	}
	if err != nil {
		return zero, err
	}
	_, receiptErr := workerReadReceipt(w, "COMPLETE", key)
	names, listErr := offlineList(w, 4)
	w.Close()
	if listErr != nil {
		return zero, listErr
	}
	if receiptErr == nil || (errors.Is(receiptErr, os.ErrNotExist) && len(names) == 0 && resume) {
		return finishRFFInstall(ctx, d, archive, id, digest, key, disk, b, stable, progress)
	}
	if !errors.Is(receiptErr, os.ErrNotExist) {
		return zero, receiptErr
	}
	if _, err = installRFFStaged(ctx, d, archive, id, digest, key, disk, b, stable, progress); err != nil {
		return zero, err
	}
	return finishRFFInstall(ctx, d, archive, id, digest, key, disk, b, stable, progress)
}

// The authenticated READY and INSTALL receipts protect the operation across
// interruption. No overwrite is permitted. Resume verifies the entire split
// tree against the original archive before moving any more entries.
func installRFFStaged(ctx context.Context, d *os.File, archive io.ReadSeeker, id, digest, key, disk string, b fb.Budget, stable func() error, progress fb.Progress) (RFFWorkerResult, error) {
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
	var fs syscall.Statfs_t
	if err = syscall.Fstatfs(int(d.Fd()), &fs); err != nil {
		return zero, err
	}
	vol, err := offlineIno(d)
	if err != nil {
		return zero, err
	}
	wrapper := ".rff-recovery-" + id
	w, err := offlineDirAt(d, wrapper, mount, true)
	if err != nil {
		return zero, err
	}
	defer w.Close()
	wi, err := offlineIno(w)
	if err != nil {
		return zero, err
	}
	tree, err := offlineDirAt(w, "opt", mount, false)
	if err != nil {
		return zero, err
	}
	defer tree.Close()
	ti, err := offlineIno(tree)
	if err != nil {
		return zero, err
	}
	plan, err := workerReadReceipt(w, "READY", key)
	if err != nil {
		return zero, err
	}
	expected := rffWorkerPlan{Version: 1, Digest: digest, Fingerprint: plan.Fingerprint, Filesystem: fmt.Sprint(fs.Fsid), Disk: disk, ID: id, Volume: vol, Wrapper: wi, Tree: ti, LostFound: lost}
	if plan != expected || !validDigest(plan.Fingerprint) {
		return zero, ErrRestorePlan
	}
	names, err := offlineList(w, 4)
	if err != nil {
		return zero, err
	}
	for _, n := range names {
		if n != "READY" && n != "opt" && n != "INSTALL" && n != "COMPLETE" {
			return zero, ErrRestorePlan
		}
	}
	receipt := func(name string) (bool, error) {
		p, err := workerReadReceipt(w, name, key)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if p != plan {
			return false, ErrRestorePlan
		}
		return true, nil
	}
	started, err := receipt("INSTALL")
	if err != nil {
		return zero, err
	}
	complete, err := receipt("COMPLETE")
	if err != nil || (complete && !started) {
		return zero, ErrRestorePlan
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stable(); err != nil {
			return err
		}
		n, err := targetOfflineLostFound(d, mount)
		if err != nil || n != lost {
			return ErrOffline
		}
		n, err = offlineLocate(d, wrapper)
		if err != nil || n != wi {
			return ErrRestorePlan
		}
		n, err = offlineLocate(w, "opt")
		if err != nil || n != ti {
			return ErrRestorePlan
		}
		return nil
	}
	if err = check(); err != nil {
		return zero, err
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
	var root tar.Header
	omissions := 0
	scan := func(visit func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
		if _, err := archive.Seek(0, io.SeekStart); err != nil {
			return FullResult{}, err
		}
		r, err := inspectRFF(ctx, archive, archiveKey, b, progress, visit)
		if err == nil && r.SHA256 != digest {
			err = ErrRestorePlan
		}
		return r, err
	}
	result, err := scan(func(h *tar.Header) (io.WriteCloser, error) {
		keep, err := replacementEntry(h)
		if err != nil {
			return nil, &offlinePathError{h.Name, err}
		}
		if !keep {
			omissions++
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
	// The native lost+found is never replaced. A backed-up lost+found must be
	// an empty, native-style directory; its archived metadata remains staged.
	if n, e := offlineLocate(tree, "lost+found"); e != nil {
		return zero, e
	} else if n != 0 {
		f, e := openAt(tree, "lost+found")
		if e != nil {
			return zero, e
		}
		e = checkOfflineLostFound(f, mount)
		f.Close()
		if e != nil {
			return zero, e
		}
	}
	if !started {
		n, h, e := workerFingerprint(ctx, w, "opt", mount, b)
		if e != nil || n != ti || h != plan.Fingerprint {
			return zero, ErrRestorePlan
		}
	}
	// Enumerate the exact combined namespace. Any extra/missing entry, alias,
	// altered metadata or content fails the authenticated archive read-back.
	verify := func() (map[string]bool, error) {
		if err := check(); err != nil {
			return nil, err
		}
		staged, e := offlineList(tree, b.Entries)
		if e != nil {
			return nil, e
		}
		installed, e := offlineList(d, b.Entries+2)
		if e != nil {
			return nil, e
		}
		placement := map[string]bool{}
		for _, n := range staged {
			placement[n] = false
		}
		for _, n := range installed {
			if n == wrapper || n == "lost+found" {
				continue
			}
			if _, ok := placement[n]; ok || !started {
				return nil, ErrRestorePlan
			}
			placement[n] = true
		}
		if len(placement) > b.Entries {
			return nil, ErrLimit
		}
		locate := func(name string) (*os.File, string, error) {
			if name == "opt" {
				return workerParent(w, name, mount)
			}
			rel := strings.TrimPrefix(name, "opt/")
			top := strings.SplitN(rel, "/", 2)[0]
			side, ok := placement[top]
			if !ok {
				return nil, "", ErrRestorePlan
			}
			if side {
				return workerParent(d, rel, mount)
			}
			return workerParent(tree, rel, mount)
		}
		if e = workerCheckLocated(ctx, mount, scan, locate, len(placement), started, replacementEntry); e != nil {
			return nil, e
		}
		return placement, check()
	}
	placement, err := verify()
	if err != nil {
		return zero, err
	}
	if !started {
		if err = workerReceipt(w, "INSTALL", key, plan); err != nil {
			return zero, err
		}
		started = true
	}
	move := make([]string, 0, len(placement))
	for n, installed := range placement {
		if !installed && n != "lost+found" {
			move = append(move, n)
		}
	}
	if complete && len(move) != 0 {
		return zero, ErrRestorePlan
	}
	sort.Strings(move)
	for _, name := range move {
		if err = check(); err != nil {
			return zero, err
		}
		if err = unix.Renameat2(int(tree.Fd()), name, int(d.Fd()), name, unix.RENAME_NOREPLACE); err != nil {
			return zero, err
		}
		if err = errors.Join(tree.Sync(), d.Sync()); err != nil {
			return zero, err
		}
	}
	placement, err = verify()
	if err != nil {
		return zero, err
	}
	for n, installed := range placement {
		if !installed && n != "lost+found" {
			return zero, ErrRestorePlan
		}
	}
	if err = check(); err != nil {
		return zero, err
	}
	// Match the root's supported metadata only after all children verify.
	// Do not change the root on an already completed resume; detect drift.
	if !complete {
		if err = unix.Fchown(int(d.Fd()), root.Uid, root.Gid); err != nil {
			return zero, err
		}
		if err = unix.Fchmod(int(d.Fd()), uint32(root.Mode)); err != nil {
			return zero, err
		}
		if err = unix.UtimesNanoAt(int(d.Fd()), ".", []unix.Timespec{{Nsec: unix.UTIME_OMIT}, unix.NsecToTimespec(root.ModTime.UnixNano())}, 0); err != nil {
			return zero, err
		}
		if err = d.Sync(); err != nil {
			return zero, err
		}
	}
	raw, err := workerRaw(d)
	if err != nil || raw.Uid != uint32(root.Uid) || raw.Gid != uint32(root.Gid) || int64(raw.Mode&07777) != root.Mode || raw.Mtim.Nano() != root.ModTime.UnixNano() {
		return zero, ErrRestorePlan
	}
	if err = check(); err != nil {
		return zero, err
	}
	if !complete {
		if err = workerReceipt(w, "COMPLETE", key, plan); err != nil {
			return zero, err
		}
	}
	if err = errors.Join(w.Sync(), d.Sync()); err != nil {
		return zero, err
	}
	return RFFWorkerResult{Archive: result, Transaction: id, State: "replacement_published", Omissions: omissions, Destination: filepath.Clean(d.Name())}, nil
}

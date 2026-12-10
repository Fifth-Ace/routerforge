//go:build linux

package universalbackup

import (
	"context"
	"fmt"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

type offlinePathError struct {
	path  string
	cause error
}

func (e *offlinePathError) Error() string { return fmt.Sprintf("%v at %q", e.cause, e.path) }
func (e *offlinePathError) Unwrap() error { return e.cause }

type OfflinePreflightResult struct {
	OfflineResult
	Packages             int    `json:"packages"`
	TargetFreeBytes      int64  `json:"target_free_bytes"`
	TargetRequiredBytes  int64  `json:"target_required_bytes"`
	SafetyReserve        int64  `json:"safety_reserve_bytes"`
	TargetLostFound      bool   `json:"target_lost_found"`
	TargetFreeInodes     uint64 `json:"target_free_inodes"`
	TargetRequiredInodes uint64 `json:"target_required_inodes"`
}

func checkOfflineLostFound(f *os.File, mount string) error {
	id, err := mountID(f)
	if err != nil || id != mount {
		return ErrOffline
	}
	st, err := f.Stat()
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return ErrOffline
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || raw.Uid != 0 || raw.Gid != 0 || st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return ErrOffline
	}
	if err = offlineNoXattr(fdPath(f), false); err != nil {
		return err
	}
	// Even a directory read may update atime on the writable target.
	fd, err := unix.Open(fdPath(f), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOATIME, 0)
	if err != nil {
		return err
	}
	d := os.NewFile(uintptr(fd), "lost+found")
	defer d.Close()
	if names, err := d.Readdirnames(1); err != io.EOF || len(names) != 0 {
		return ErrOffline
	}
	return nil
}

func targetOfflineLostFound(d *os.File, mount string) (uint64, error) {
	f, err := openAt(d, "lost+found")
	if err != nil {
		return 0, &offlinePathError{"lost+found", err}
	}
	defer f.Close()
	if err = checkOfflineLostFound(f, mount); err != nil {
		return 0, &offlinePathError{"lost+found", err}
	}
	return offlineIno(f)
}

// OfflinePreflight reads directory metadata and the bounded opkg status file.
// Regular file payloads are not opened.
func OfflinePreflight(ctx context.Context, source, volume string) (OfflinePreflightResult, error) {
	var out OfflinePreflightResult
	src, err := openOfflineVolume(source, true)
	if err != nil {
		return out, err
	}
	defer src.Close()
	dst, err := openOfflineVolume(volume, false)
	if err != nil {
		return out, err
	}
	defer dst.Close()
	a, err := statDev(src)
	if err != nil {
		return out, err
	}
	b, err := statDev(dst)
	if err != nil || a == b {
		return out, ErrOffline
	}
	targetMount, err := mountID(dst)
	if err != nil {
		return out, err
	}
	if _, err = targetOfflineLostFound(dst, targetMount); err != nil {
		return out, err
	}
	out.TargetLostFound = true
	inventory, err := (Store{Root: source}).migrationTarget(ctx)
	if err != nil || inventory.pending != 0 || len(inventory.packages) == 0 {
		return out, &offlinePathError{"opt/lib/opkg/status", fmt.Errorf("invalid or pending opkg inventory: %w", ErrOffline)}
	}
	out.Packages = len(inventory.packages)
	id, err := mountID(src)
	if err != nil {
		return out, err
	}
	walk := offlineCapture{ctx: ctx, mount: id, links: map[offlineInode]*offlineLink{}}
	if err = walk.visit(src, "opt", ""); err != nil {
		return out, err
	}
	if err = walk.checkLinks(); err != nil {
		return out, err
	}
	out.OfflineResult = walk.result
	out.SafetyReserve = fullReserve
	out.TargetFreeBytes, err = fullFree(dst)
	if err != nil {
		return out, err
	}
	var fs syscall.Statfs_t
	if err = syscall.Fstatfs(int(dst.Fd()), &fs); err != nil {
		return out, err
	}
	out.TargetRequiredBytes = offlineRequiredSpace(out.Bytes, out.Entries, int64(fs.Bsize))
	out.TargetFreeInodes = fs.Ffree
	out.TargetRequiredInodes = uint64(out.Entries) + 8
	if err = checkOfflineSpace(out.TargetRequiredBytes, out.Entries, out.TargetFreeBytes, fs.Ffree); err != nil {
		return out, err
	}
	return out, ctx.Err()
}

func offlineRequiredSpace(bytes int64, entries int, block int64) int64 {
	// Worst-case archive and restored bytes, TAR/envelope overhead, block
	// rounding, directory metadata, and a fixed reserve on the target.
	return 2*bytes + int64(entries)*(2*block+4096) + fullReserve
}

func checkOfflineSpace(required int64, entries int, free int64, freeInodes uint64) error {
	if free < required || freeInodes < uint64(entries)+8 {
		return fmt.Errorf("%w: need %d bytes and %d free inodes; have %d bytes and %d free inodes", ErrFullSpace, required, entries+8, free, freeInodes)
	}
	return nil
}

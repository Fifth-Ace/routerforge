//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

var errUniversalExport = errors.New("BACKUP_EXTERNAL_COPY_UNAVAILABLE_OR_UNCERTAIN")

// A child with no key receives only verified ciphertext on stdin. The mount
// must already exist and must not be another alias of the Entware device.
func universalBackupExportWorker(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 4 || args[0] != "put-ubr" || !recoveryMountRE.MatchString(args[1]) || !ub.Encrypted(args[2]) || !recoveryMountRE.MatchString(args[3]) {
		return errUniversalExport
	}
	mounts, e := recoveryReadMounts()
	if e != nil {
		return e
	}
	var m recoveryMount
	for _, v := range mounts {
		if v.ID == args[1] {
			m = v
			break
		}
	}
	if m.ID == "" {
		return errUniversalExport
	}
	root, e := recoveryOpenDir(m.Point, m)
	if e != nil {
		return e
	}
	defer root.Close()
	st, e := root.Stat()
	if e != nil {
		return e
	}
	source, e := os.Stat("/opt")
	if e != nil {
		return e
	}
	if st.Sys().(*syscall.Stat_t).Dev == source.Sys().(*syscall.Stat_t).Dev {
		return errUniversalExport
	}
	p := filepath.Join(recoveryFDPath(root), "routerforge-universal-backup")
	if e = os.Mkdir(p, 0700); e != nil && !os.IsExist(e) {
		return e
	}
	dir, e := recoveryOpenDir(p, m)
	if e != nil {
		return e
	}
	defer dir.Close()
	if e = writeUniversalExternal(dir, m, args[2], args[3], in); e != nil {
		return e
	}
	// An unmounted/replaced destination must not be reported as a successful copy.
	current, e := recoveryReadMounts()
	if e != nil {
		return e
	}
	found := false
	for _, v := range current {
		if v.ID == m.ID {
			found = true
			break
		}
	}
	if !found {
		return errUniversalExport
	}
	_, e = fmt.Fprintln(out, args[3])
	return e
}

// Never overwrite. The temporary file is not an archive, even on interruption.
// Publication uses a hard link, requiring a filesystem supporting it. A failure
// after link creation is uncertain: do not automatically remove a final name.
func writeUniversalExternal(dir *os.File, m recoveryMount, name, digest string, in io.Reader) error {
	if !ub.Encrypted(name) || !recoveryMountRE.MatchString(digest) || !recoveryFDOnMount(dir, m) {
		return errUniversalExport
	}
	base := recoveryFDPath(dir)
	final := filepath.Join(base, name)
	if _, e := os.Lstat(final); !errors.Is(e, os.ErrNotExist) {
		return errUniversalExport
	}
	f, e := os.CreateTemp(base, ".ubr-partial-")
	if e != nil {
		return e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if !recoveryFDOnMount(f, m) {
		return errUniversalExport
	}
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	// The source is bounded; leave normal operating free space on the destination.
	var total int64
	for {
		n, re := in.Read(buf)
		if n > 0 {
			if int64(n) > ub.MaxArchiveBytes-total {
				return ub.ErrLimit
			}
			if total == 0 || total/(1<<20) != (total+int64(n))/(1<<20) {
				var fs syscall.Statfs_t
				if e = syscall.Statfs(base, &fs); e != nil || fs.Bsize <= 0 || uint64(fs.Bavail) < ((32<<20)+uint64(n)+uint64(fs.Bsize)-1)/uint64(fs.Bsize) {
					return errUniversalExport
				}
			}
			if _, e = io.MultiWriter(f, hash).Write(buf[:n]); e != nil {
				return e
			}
			total += int64(n)
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	if total <= 0 || hex.EncodeToString(hash.Sum(nil)) != digest {
		return errUniversalExport
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if _, e = f.Seek(0, 0); e != nil {
		return e
	}
	hash.Reset()
	n, e := io.CopyBuffer(hash, io.LimitReader(f, ub.MaxArchiveBytes+1), buf)
	if e != nil || n != total || hex.EncodeToString(hash.Sum(nil)) != digest {
		return errUniversalExport
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != total {
		return errUniversalExport
	}
	// Verify the name still refers to our open file before and after publication.
	same, e := os.Lstat(f.Name())
	if e != nil || !os.SameFile(st, same) {
		return errUniversalExport
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Link(f.Name(), final); e != nil {
		return e
	}
	same, e = os.Lstat(final)
	if e != nil || !os.SameFile(st, same) {
		return errUniversalExport
	}
	if e = os.Remove(f.Name()); e != nil {
		return e
	}
	return dir.Sync()
}

func (s *universalBackupService) export(ctx context.Context, q universalBackupRequest) (ub.Result, error) {
	// Share the existing external-storage worker slot; don't run two SMB jobs.
	select {
	case recoveryStorageSlot <- struct{}{}:
	default:
		return ub.Result{}, errUniversalExport
	}
	defer func() { <-recoveryStorageSlot }()
	result, e := s.store.VerifyKey(ctx, q.Name, q.Key)
	if e != nil {
		return ub.Result{}, e
	}
	f, e := s.store.Open(q.Name)
	if e != nil {
		return ub.Result{}, e
	}
	defer f.Close()
	exe, e := os.Executable()
	if e != nil {
		return ub.Result{}, e
	}
	cmd, e := safety.CommandContext(ctx, exe, "--recovery-storage-worker", "put-ubr", q.MountID, q.Name, result.SHA256)
	if e != nil {
		return ub.Result{}, e
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = f
	cmd.Stderr = io.Discard
	reply := &recoveryLimitedOutput{max: 128}
	cmd.Stdout = reply
	if e = cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return ub.Result{}, ctx.Err()
		}
		return ub.Result{}, errUniversalExport
	}
	if strings.TrimSpace(reply.b.String()) != result.SHA256 {
		return ub.Result{}, errUniversalExport
	}
	return result, nil
}

// Read only an explicitly named encrypted UBR export, from the exact selected
// mount. A child process isolates potentially blocking network filesystem IO.
// No key is sent to this worker. Parent verifies the complete encrypted stream.
func universalBackupImportWorker(args []string, out io.Writer) error {
	if len(args) != 3 || args[0] != "get-ubr" || !recoveryMountRE.MatchString(args[1]) || !ub.Encrypted(args[2]) {
		return errUniversalExport
	}
	mounts, e := recoveryReadMounts()
	if e != nil {
		return e
	}
	var m recoveryMount
	for _, v := range mounts {
		if v.ID == args[1] {
			m = v
			break
		}
	}
	if m.ID == "" {
		return errUniversalExport
	}
	root, e := recoveryOpenDir(m.Point, m)
	if e != nil {
		return e
	}
	defer root.Close()
	dir, e := recoveryOpenDir(filepath.Join(recoveryFDPath(root), "routerforge-universal-backup"), m)
	if e != nil {
		return e
	}
	defer dir.Close()
	return readUniversalExternal(dir, m, args[2], out, func() error {
		rows, e := recoveryReadMounts()
		if e != nil {
			return e
		}
		for _, v := range rows {
			if v.ID == m.ID {
				return nil
			}
		}
		return errUniversalExport
	})
}
func readUniversalExternal(dir *os.File, m recoveryMount, name string, out io.Writer, check func() error) error {
	if !ub.Encrypted(name) || !recoveryFDOnMount(dir, m) {
		return errUniversalExport
	}
	fd, e := syscall.Open(filepath.Join(recoveryFDPath(dir), name), syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > ub.MaxArchiveBytes || !recoveryFDOnMount(f, m) {
		return errUniversalExport
	}
	n, e := io.CopyBuffer(out, io.LimitReader(f, ub.MaxArchiveBytes+1), make([]byte, 64<<10))
	if e != nil {
		return e
	}
	after, e := f.Stat()
	if e != nil || n != before.Size() || n != after.Size() || !before.ModTime().Equal(after.ModTime()) || !os.SameFile(before, after) {
		return errUniversalExport
	}
	return check()
}
func (s *universalBackupService) importExternal(ctx context.Context, q universalBackupRequest, progress ub.Progress) (ub.Result, error) {
	select {
	case recoveryStorageSlot <- struct{}{}:
	default:
		return ub.Result{}, errUniversalExport
	}
	defer func() { <-recoveryStorageSlot }()
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	exe, e := os.Executable()
	if e != nil {
		return ub.Result{}, e
	}
	cmd, e := safety.CommandContext(childCtx, exe, "--recovery-storage-worker", "get-ubr", q.MountID, q.Name)
	if e != nil {
		return ub.Result{}, e
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = io.Discard
	// EOF means successful exit, not merely closed stdout. Any source failure
	// reaches ImportReader before archive publication.
	rd, wr := io.Pipe()
	cmd.Stdout = wr
	done := make(chan struct{})
	go func() {
		defer close(done)
		e := cmd.Run()
		if e != nil {
			e = errUniversalExport
			if childCtx.Err() != nil {
				e = childCtx.Err()
			}
		}
		_ = wr.CloseWithError(e)
	}()
	result, e := s.store.ImportReader(ctx, q.Name, q.Key, rd, progress)
	_ = rd.Close()
	cancel()
	<-done
	return result, e
}

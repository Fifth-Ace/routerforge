//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

var errUniversalExport = errors.New("BACKUP_EXTERNAL_COPY_UNAVAILABLE_OR_UNCERTAIN")

// The child receives verified archive bytes over stdin, without the archive key. The mount
// must already exist and must not be another alias of the Entware device.
var externalPlainName = regexp.MustCompile(`^backup-[0-9a-f]{32}\.tar\.gz$`)

func externalSelectiveName(name string) bool {
	return ub.Encrypted(name) || externalPlainName.MatchString(name)
}

func externalExportName(name string) bool {
	return externalSelectiveName(name) || ub.IsFullArchive(name)
}

// The child receives verified archive bytes over stdin, without the archive key.
// The destination must already be mounted independently of Entware.
func universalBackupExportWorker(args []string, in io.Reader, out io.Writer) error {
	if (len(args) != 4 && len(args) != 5) || args[0] != "put-ubr" || !recoveryMountRE.MatchString(args[1]) || !externalExportName(args[2]) || !recoveryMountRE.MatchString(args[3]) {
		return errUniversalExport
	}
	dir, m, e := openMountedBackupDir(args[1], true)
	if e != nil {
		return e
	}
	defer dir.Close()
	checkBinding := func() error {
		if len(args) == 5 {
			return checkMountedBackupBinding(dir, m, args[4])
		}
		return nil
	}
	if e = checkBinding(); e != nil {
		return e
	}
	if e = writeUniversalExternal(dir, m, args[2], args[3], in, checkBinding); e != nil {
		return e
	}
	if e = checkBinding(); e != nil {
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
func writeUniversalExternal(dir *os.File, m recoveryMount, name, digest string, in io.Reader, checks ...func() error) error {
	if !externalExportName(name) || !recoveryMountRE.MatchString(digest) || !recoveryFDOnMount(dir, m) {
		return errUniversalExport
	}
	base := recoveryFDPath(dir)
	final := filepath.Join(base, name)
	if _, e := os.Lstat(final); !errors.Is(e, os.ErrNotExist) {
		if e != nil || !ub.IsFullArchive(name) {
			return errUniversalExport
		}
		// A replay may follow an uncertain response. Accept only the original
		// verified digest after reading the entire existing remote object.
		hash := sha256.New()
		check := func() error {
			if hex.EncodeToString(hash.Sum(nil)) != digest {
				return errUniversalExport
			}
			return nil
		}
		if err := readUniversalExternal(dir, m, name, hash, check); err != nil {
			return err
		}
		if err := dir.Sync(); err != nil {
			return err
		}
		// The parent waits for both stdin forwarding and the worker.
		// Drain its bounded verified input to allow the replay to finish.
		sum := sha256.New()
		n, err := io.CopyBuffer(sum, io.LimitReader(in, ub.MaxArchiveBytes+1), make([]byte, 64<<10))
		if err != nil || n <= 0 || n > ub.MaxArchiveBytes || hex.EncodeToString(sum.Sum(nil)) != digest {
			return errUniversalExport
		}
		return nil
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
	for _, check := range checks {
		if e = check(); e != nil {
			return e
		}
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
	result, e := s.store.VerifyKey(ctx, q.Name, q.Key)
	if e != nil {
		return ub.Result{}, e
	}
	f, e := s.store.Open(q.Name)
	if e != nil {
		return ub.Result{}, e
	}
	defer f.Close()
	if q.StorageProfileID != "" {
		profile, err := s.nativeProfile(q.StorageProfileID, false)
		if err != nil {
			return ub.Result{}, errNativeBackup
		}
		info, err := f.Stat()
		if err != nil {
			return ub.Result{}, err
		}
		if err := s.publishNative(ctx, profile, q.Name, result.SHA256, info.Size(), f); err != nil {
			return ub.Result{}, err
		}
		return result, nil
	}

	if e = exportVerifiedArchive(ctx, q.MountID, q.Name, result.SHA256, f); e != nil {
		return ub.Result{}, e
	}
	return result, nil
}

func exportVerifiedArchive(ctx context.Context, mountID, name, digest string, source io.Reader) error {
	return exportVerifiedArchiveBound(ctx, mountID, name, digest, "", source)
}

func exportVerifiedArchiveBound(ctx context.Context, mountID, name, digest, binding string, source io.Reader) error {
	select {
	case recoveryStorageSlot <- struct{}{}:
	default:
		return errUniversalExport
	}
	defer func() { <-recoveryStorageSlot }()
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	args := []string{"--recovery-storage-worker", "put-ubr", mountID, name, digest}
	if binding != "" {
		args = append(args, binding)
	}
	cmd, e := safety.CommandContext(ctx, exe, args...)
	if e != nil {
		return e
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = source
	cmd.Stderr = io.Discard
	reply := &recoveryLimitedOutput{max: 128}
	cmd.Stdout = reply
	if e = cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errUniversalExport
	}
	if strings.TrimSpace(reply.b.String()) != digest {
		return errUniversalExport
	}
	return nil
}

// Read only an explicitly named encrypted UBR export, from the exact selected
// mount. A child process isolates potentially blocking network filesystem IO.
// No key is sent to this worker. Parent verifies the complete encrypted stream.
func universalBackupImportWorker(args []string, out io.Writer) error {
	if len(args) != 3 || !recoveryMountRE.MatchString(args[1]) ||
		(args[0] != "get-ubr" && args[0] != "list-ubr") ||
		(args[0] == "get-ubr" && !externalExportName(args[2])) ||
		(args[0] == "list-ubr" && args[2] != "") {
		return errUniversalExport
	}
	mounts, err := recoveryReadMounts()
	if err != nil {
		return err
	}
	var mount recoveryMount
	for _, candidate := range mounts {
		if candidate.ID == args[1] {
			mount = candidate
			break
		}
	}
	if mount.ID == "" {
		return errUniversalExport
	}
	root, err := recoveryOpenDir(mount.Point, mount)
	if err != nil {
		return err
	}
	defer root.Close()
	check := func() error {
		rows, err := recoveryReadMounts()
		if err != nil {
			return err
		}
		for _, candidate := range rows {
			if candidate.ID == mount.ID {
				return nil
			}
		}
		return errUniversalExport
	}
	dir, err := recoveryOpenDir(filepath.Join(recoveryFDPath(root), "routerforge-universal-backup"), mount)
	if errors.Is(err, os.ErrNotExist) && args[0] == "list-ubr" {
		if err := check(); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode([]ub.Archive{})
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	if args[0] == "list-ubr" {
		return listUniversalExternal(dir, mount, out, check)
	}
	return readUniversalExternal(dir, mount, args[2], out, check)
}

func listUniversalExternal(dir *os.File, mount recoveryMount, out io.Writer, check func() error) error {
	if !recoveryFDOnMount(dir, mount) {
		return errUniversalExport
	}
	files, err := dir.ReadDir(1025)
	if err != nil && err != io.EOF {
		return err
	}
	if len(files) > 1024 {
		return ub.ErrLimit
	}
	rows := make([]ub.Archive, 0)
	for _, file := range files {
		if !externalExportName(file.Name()) || !file.Type().IsRegular() {
			continue
		}
		info, err := file.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= ub.MaxArchiveBytes {
			rows = append(rows, ub.Archive{Name: file.Name(), Size: info.Size(), Created: info.ModTime()})
		}
	}
	if err := check(); err != nil {
		return err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return json.NewEncoder(out).Encode(rows)
}

func readUniversalExternal(dir *os.File, m recoveryMount, name string, out io.Writer, check func() error) error {
	if !externalExportName(name) || !recoveryFDOnMount(dir, m) {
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
	var result ub.Result
	consume := func(reader io.Reader) error {
		var err error
		result, err = s.store.ImportReader(ctx, q.Name, q.Key, reader, progress)
		return err
	}
	if q.StorageProfileID != "" {
		err := s.readNativeArchive(ctx, q.StorageProfileID, q.Name, 0, consume)
		return result, err
	}
	err := readVerifiedExternal(ctx, q.MountID, q.Name, consume)
	return result, err
}

func readVerifiedExternal(ctx context.Context, mountID, name string, consume func(io.Reader) error) error {
	select {
	case recoveryStorageSlot <- struct{}{}:
	default:
		return errUniversalExport
	}
	defer func() { <-recoveryStorageSlot }()
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	cmd, e := safety.CommandContext(childCtx, exe, "--recovery-storage-worker", "get-ubr", mountID, name)
	if e != nil {
		return e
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
	e = consume(rd)
	_ = rd.Close()
	cancel()
	<-done
	return e
}

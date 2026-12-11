//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/hmac"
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

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"golang.org/x/sys/unix"
)

var workerID = regexp.MustCompile("^[a-f0-9]{32}$")

type RFFWorkerResult struct {
	Archive     FullResult
	Transaction string
	State       string
	Destination string
	Omissions   int
}

type rffWorkerPlan struct {
	Version                                   int
	Digest, Fingerprint, Filesystem, Disk, ID string
	Volume, Wrapper, Tree, LostFound          uint64
}

func workerReceipt(d *os.File, name, key string, plan rffWorkerPlan) error {
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	tag, err := offlineJournalMAC(key, append([]byte("RFF worker journal\x00"+name+"\x00"), data...))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(fdPath(d), ".receipt-")
	if err != nil {
		return err
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if _, err = fmt.Fprintf(f, "%x\n%s", tag, data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), filepath.Join(fdPath(d), name)); err != nil {
		return err
	}
	if err = os.Remove(f.Name()); err != nil {
		return err
	}
	return d.Sync()
}

func workerReadReceipt(d *os.File, name, key string) (rffWorkerPlan, error) {
	var p rffWorkerPlan
	raw, err := offlineReceipt(d, name, 8192)
	if err != nil {
		return p, err
	}
	tag, body, ok := bytes.Cut(raw, []byte{'\n'})
	expected, err := hex.DecodeString(string(tag))
	if !ok || err != nil {
		return p, ErrRestorePlan
	}
	actual, err := offlineJournalMAC(key, append([]byte("RFF worker journal\x00"+name+"\x00"), body...))
	if err != nil || !hmac.Equal(expected, actual) || json.Unmarshal(body, &p) != nil {
		return rffWorkerPlan{}, ErrRestorePlan
	}
	return p, nil
}

func workerDisk(dev uint64) (string, error) {
	p, err := filepath.EvalSymlinks(fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(dev), unix.Minor(dev)))
	if err != nil || !strings.HasPrefix(p, "/sys/devices/") || strings.HasPrefix(p, "/sys/devices/virtual/") {
		return "", fmt.Errorf("cannot identify physical block device: %w", ErrOffline)
	}
	if _, err = os.Stat(filepath.Join(p, "partition")); err == nil {
		p = filepath.Dir(p)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if _, err = os.Stat(filepath.Join(p, "device")); err != nil {
		return "", ErrOffline
	}
	return p, nil
}

func rffWorkerTarget(volume string, archive *os.File) (*os.File, string, error) {
	d, err := openOfflineVolume(volume, false)
	if err != nil {
		return nil, "", err
	}
	disk, err := rffWorkerDisks(d, archive)
	if err != nil {
		d.Close()
		return nil, "", err
	}
	return d, disk, nil
}

func rffWorkerDisks(d, archive *os.File) (string, error) {
	raw, err := workerRaw(d)
	if err != nil {
		return "", err
	}
	target, err := workerDisk(uint64(raw.Dev))
	if err != nil {
		return "", err
	}
	a, err := workerRaw(archive)
	if err != nil {
		return "", err
	}
	protected := []uint64{uint64(a.Dev)}
	for _, name := range []string{"/", "/opt", "/proc/self/exe"} {
		st, err := os.Stat(name)
		if os.IsNotExist(err) && name == "/opt" {
			continue
		}
		if err != nil {
			return "", err
		}
		raw, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return "", ErrOffline
		}
		protected = append(protected, uint64(raw.Dev))
	}
	for _, dev := range protected {
		disk, err := workerDisk(dev)
		// Fail closed on stacked devices and mounts without resolvable backing disks.
		if err != nil || disk == target {
			return "", fmt.Errorf("target independence cannot be proven: %w", ErrOffline)
		}
	}
	return target, nil
}

func workerArchive(name string) (*os.File, error) {
	if !filepath.IsAbs(name) || filepath.Clean(name) != name || !strings.HasSuffix(name, ".rff") {
		return nil, ErrOffline
	}
	parent, err := openRoot(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	pin, err := openAt(parent, filepath.Base(name))
	if err != nil {
		return nil, err
	}
	defer pin.Close()
	st, err := pin.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
		return nil, ErrOffline
	}
	fd, err := unix.Open(fdPath(pin), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOATIME, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// RunRFFWorker stages, publishes or reverses a complete directory tree on
// an already mounted, independent ext4 filesystem. No active mount is changed.
func RunRFFWorker(ctx context.Context, action, archive, volume, id, digest, key string, progress fb.Progress) (RFFWorkerResult, error) {
	var zero RFFWorkerResult
	if !workerID.MatchString(id) || !validDigest(digest) || !ValidKey(key) {
		return zero, ErrOffline
	}
	f, err := workerArchive(archive)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	return RunRFFWorkerFile(ctx, action, f, volume, "", id, digest, key, progress)
}

func RunRFFWorkerFile(ctx context.Context, action string, f *os.File, volume, expectedMount, id, digest, key string, progress fb.Progress) (RFFWorkerResult, error) {
	var zero RFFWorkerResult
	d, disk, err := rffWorkerTarget(volume, f)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	before, err := d.Stat()
	if err != nil {
		return zero, err
	}
	mount, err := mountID(d)
	if err != nil || (expectedMount != "" && mount != expectedMount) {
		return zero, ErrOffline
	}
	stable := func() error {
		now, phys, err := rffWorkerTarget(volume, f)
		if err != nil {
			return err
		}
		defer now.Close()
		st, err := now.Stat()
		if err != nil || !os.SameFile(before, st) || phys != disk {
			return ErrOffline
		}
		id, err := mountID(now)
		if err != nil || id != mount {
			return ErrOffline
		}
		return ctx.Err()
	}
	budget, err := fullBudget()
	if err != nil {
		return zero, err
	}
	out, err := runRFFWorker(ctx, d, f, action, id, digest, key, disk, budget, stable, progress)
	if err == nil && out.Destination != "" {
		out.Destination = filepath.Join(volume, out.Destination)
	}
	return out, err
}

func runRFFWorker(ctx context.Context, d *os.File, archive io.ReadSeeker, action, id, digest, key, disk string, b fb.Budget, stable func() error, progress fb.Progress) (RFFWorkerResult, error) {
	return runRFFWorkerWithPolicy(ctx, d, archive, action, id, digest, key, disk, b, stable, progress, workerEntry)
}

func runRFFWorkerWithPolicy(ctx context.Context, d *os.File, archive io.ReadSeeker, action, id, digest, key, disk string, b fb.Budget, stable func() error, progress fb.Progress, policy workerEntryPolicy) (RFFWorkerResult, error) {
	var zero RFFWorkerResult
	switch action {
	case "preflight", "status", "stage", "promote", "resume", "rollback":
	default:
		return zero, ErrOffline
	}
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
	volume, err := offlineIno(d)
	if err != nil {
		return zero, err
	}
	wrapperName, final := ".rff-recovery-"+id, "rff-restored-"+id
	plan := rffWorkerPlan{Version: 1, Digest: digest, Filesystem: fmt.Sprint(fs.Fsid), Disk: disk, ID: id, Volume: volume, LostFound: lost}
	checkTarget := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stable(); err != nil {
			return err
		}
		ino, err := targetOfflineLostFound(d, mount)
		if err != nil || ino != lost {
			return ErrOffline
		}
		return nil
	}
	if err = checkTarget(); err != nil {
		return zero, err
	}
	header := make([]byte, len(rffMagic)+4)
	_, err = io.ReadFull(archive, header)
	if err != nil {
		return zero, err
	}
	archiveKey := key
	if string(header[:len(rffMagic)]) == rffMagic && header[len(header)-1] == 0 {
		// For plaintext archives the separately supplied transaction key protects the journal.
		archiveKey = ""
	}
	scan := func(visit fb.EntryVisitor) (FullResult, error) {
		if _, err := archive.Seek(0, io.SeekStart); err != nil {
			return FullResult{}, err
		}
		r, err := inspectRFF(ctx, archive, archiveKey, b, progress, visit)
		if err == nil && r.SHA256 != digest {
			err = ErrRestorePlan
		}
		return r, err
	}
	omissions := 0
	result, err := scan(func(h *tar.Header) (io.WriteCloser, error) {
		keep, err := policy(h)
		if err != nil {
			return nil, &offlinePathError{h.Name, err}
		}
		if !keep {
			omissions++
		}
		return nil, nil
	})
	if err != nil {
		return zero, err
	}
	out := RFFWorkerResult{Archive: result, Transaction: id, Omissions: omissions}
	if action == "stage" || action == "preflight" {
		if fs.Bsize <= 0 || result.Bytes < 0 || result.Bytes > b.Bytes {
			return zero, ErrLimit
		}
		free, err := fullFree(d)
		if err != nil {
			return zero, err
		}
		required := result.Bytes + int64(result.Entries)*(2*int64(fs.Bsize)+4096) + fullReserve
		if err = checkOfflineSpace(required, result.Entries, free, fs.Ffree); err != nil {
			return zero, err
		}
		if err = checkTarget(); err != nil {
			return zero, err
		}
		targetNames, err := offlineList(d, 1)
		if err != nil || len(targetNames) != 1 || targetNames[0] != "lost+found" {
			return zero, fmt.Errorf("target must contain only lost+found before staging: %w", ErrOffline)
		}
		if ino, err := offlineLocate(d, final); err != nil || ino != 0 {
			return zero, ErrRestorePlan
		}
		if action == "preflight" {
			out.State = "target_verified"
			return out, nil
		}
		if err = unix.Mkdirat(int(d.Fd()), wrapperName, 0700); err != nil {
			return zero, err
		}
		w, err := offlineDirAt(d, wrapperName, mount, true)
		if err != nil {
			return zero, err
		}
		defer w.Close()
		result2, err := workerExtract(ctx, w, mount, checkTarget, func(v func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
			return scan(func(h *tar.Header) (io.WriteCloser, error) {
				if err := checkTarget(); err != nil {
					return nil, err
				}
				return v(h)
			})
		}, policy)
		if err != nil {
			return zero, err
		}
		if result2 != result {
			return zero, ErrRestorePlan
		}
		if err = workerCheckStaged(ctx, w, mount, func(v func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) { return scan(v) }, policy); err != nil {
			return zero, err
		}
		plan.Wrapper, err = offlineIno(w)
		if err != nil {
			return zero, err
		}
		plan.Tree, plan.Fingerprint, err = workerFingerprint(ctx, w, "opt", mount, b)
		if err != nil {
			return zero, err
		}
		if err = checkTarget(); err != nil {
			return zero, err
		}
		if ino, err := offlineLocate(d, wrapperName); err != nil || ino != plan.Wrapper {
			return zero, ErrRestorePlan
		}
		if err = workerReceipt(w, "READY", key, plan); err != nil {
			return zero, err
		}
		if err = d.Sync(); err != nil {
			return zero, err
		}
		out.State = "staged"
		out.Destination = filepath.Join(wrapperName, "opt")
		return out, nil
	}

	w, err := offlineDirAt(d, wrapperName, mount, true)
	if err != nil {
		return zero, err
	}
	defer w.Close()
	plan.Wrapper, err = offlineIno(w)
	if err != nil {
		return zero, err
	}
	saved, err := workerReadReceipt(w, "READY", key)
	if err != nil {
		return zero, err
	}
	plan.Tree = saved.Tree
	plan.Fingerprint = saved.Fingerprint
	if saved != plan || saved.Tree == 0 || !validDigest(saved.Fingerprint) {
		return zero, ErrRestorePlan
	}
	names, err := offlineList(w, 4)
	if err != nil {
		return zero, err
	}
	for _, name := range names {
		if name != "READY" && name != "opt" && name != "PROMOTE" && name != "ROLLBACK" {
			return zero, &offlinePathError{name, ErrRestorePlan}
		}
	}
	has := func(name string) (bool, error) {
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
	promoted, err := has("PROMOTE")
	if err != nil {
		return zero, err
	}
	reversing, err := has("ROLLBACK")
	if err != nil {
		return zero, err
	}
	if (action == "promote" && (promoted || reversing)) || (action != "promote" && action != "status" && !promoted) {
		return zero, ErrRestorePlan
	}
	if action == "rollback" {
		reversing = true
	}
	from, fromName := w, "opt"
	inside, err := offlineLocate(w, "opt")
	if err != nil {
		return zero, err
	}
	outside, err := offlineLocate(d, final)
	if err != nil {
		return zero, err
	}
	published := outside == plan.Tree && inside == 0
	if published {
		from, fromName = d, final
	} else if !(inside == plan.Tree && outside == 0) {
		return zero, ErrRestorePlan
	}
	if published && !promoted {
		return zero, ErrRestorePlan
	}
	ino, hash, err := workerFingerprint(ctx, from, fromName, mount, b)
	if err != nil {
		return zero, err
	}
	if ino != plan.Tree || hash != plan.Fingerprint {
		return zero, ErrRestorePlan
	}
	checkPlacement := func() error {
		if err := checkTarget(); err != nil {
			return err
		}
		targetNames, err := offlineList(d, 3)
		if err != nil {
			return err
		}
		for _, name := range targetNames {
			if name != wrapperName && name != final && name != "lost+found" {
				return &offlinePathError{name, ErrRestorePlan}
			}
		}
		wh, err := offlineLocate(d, wrapperName)
		if err != nil || wh != plan.Wrapper {
			return ErrRestorePlan
		}
		ih, err := offlineLocate(w, "opt")
		if err != nil || ih != inside {
			return ErrRestorePlan
		}
		oh, err := offlineLocate(d, final)
		if err != nil || oh != outside {
			return ErrRestorePlan
		}
		return nil
	}
	if err = checkPlacement(); err != nil {
		return zero, err
	}
	if action == "status" {
		switch {
		case reversing && published:
			out.State = "rollback_pending"
		case reversing:
			out.State = "rolled_back"
		case published:
			out.State = "restored"
		case promoted:
			out.State = "promotion_pending"
		default:
			out.State = "staged"
		}
		return out, nil
	}
	if !promoted {
		if err = workerReceipt(w, "PROMOTE", key, plan); err != nil {
			return zero, err
		}
	}
	if action == "rollback" {
		exists, err := has("ROLLBACK")
		if err != nil {
			return zero, err
		}
		if !exists {
			if err = workerReceipt(w, "ROLLBACK", key, plan); err != nil {
				return zero, err
			}
		}
	}
	if published == reversing {
		if err = checkPlacement(); err != nil {
			return zero, err
		}
		to, toName := d, final
		if reversing {
			to, toName = w, "opt"
		}
		if err = unix.Renameat2(int(from.Fd()), fromName, int(to.Fd()), toName, unix.RENAME_NOREPLACE); err != nil {
			return zero, err
		}
		if err = errors.Join(d.Sync(), w.Sync()); err != nil {
			return zero, err
		}
		inside, outside = outside, inside
	}
	if err = checkPlacement(); err != nil {
		return zero, err
	}
	if reversing {
		out.State = "rolled_back"
		out.Destination = filepath.Join(wrapperName, "opt")
	} else {
		out.State = "restored"
		out.Destination = final
	}
	return out, nil
}

// Fingerprint the pinned tree, including exact inode and regular file content,
// after extraction. Rename preserves these fields; atime and ctime are excluded.
func workerFingerprint(ctx context.Context, parent *os.File, name, mount string, b fb.Budget) (uint64, string, error) {
	f, err := openAt(parent, name)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	root, err := offlineIno(f)
	if err != nil {
		return 0, "", err
	}
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	var entries int
	var total int64
	seen := map[uint64]bool{}
	var walk func(*os.File, *os.File, string, string, int) error
	walk = func(p, f *os.File, leaf, rel string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries++
		if entries > b.Entries || depth > 128 {
			return ErrLimit
		}
		id, err := mountID(f)
		if err != nil || id != mount {
			return ErrOffline
		}
		st, err := f.Stat()
		if err != nil {
			return err
		}
		raw, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return ErrOffline
		}
		node := struct {
			Path         string
			Stat         offlinePromotionObject
			Links        uint64
			Digest, Link string
			Attrs        map[string][]byte
		}{Path: rel, Stat: offlinePromotionStat(raw), Links: uint64(raw.Nlink)}
		symlink := st.Mode()&os.ModeSymlink != 0
		pp := fdPath(f)
		if symlink {
			pp = filepath.Join(fdPath(p), leaf)
		}
		node.Attrs, err = workerReadAttrs(pp, symlink)
		if err != nil {
			return err
		}
		switch {
		case symlink:
			node.Link, err = os.Readlink(pp)
			if err != nil {
				return err
			}
		case st.Mode().IsRegular():
			if !seen[node.Stat.Inode] {
				seen[node.Stat.Inode] = true
				if st.Size() > b.Bytes-total {
					return ErrLimit
				}
				in, err := os.Open(pp)
				if err != nil {
					return err
				}
				digest := sha256.New()
				n, err := io.Copy(digest, contextReader{ctx, io.LimitReader(in, st.Size()+1)})
				in.Close()
				if err != nil || n != st.Size() {
					return ErrSource
				}
				total += n
				node.Digest = hex.EncodeToString(digest.Sum(nil))
			}
		case st.IsDir(), st.Mode()&os.ModeNamedPipe != 0:
		default:
			return ErrOffline
		}
		if err = enc.Encode(node); err != nil {
			return err
		}
		if st.IsDir() {
			names, err := offlineList(f, b.Entries-entries)
			if err != nil {
				return err
			}
			sort.Strings(names)
			for _, child := range names {
				next, err := openAt(f, child)
				if err != nil {
					return err
				}
				err = walk(f, next, child, rel+"/"+child, depth+1)
				next.Close()
				if err != nil {
					return &offlinePathError{rel + "/" + child, err}
				}
			}
		}
		after, err := f.Stat()
		if err != nil || !same(st, after) {
			return ErrSource
		}
		return nil
	}
	if err = walk(parent, f, name, "opt", 0); err != nil {
		return 0, "", err
	}
	return root, hex.EncodeToString(hash.Sum(nil)), nil
}

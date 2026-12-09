//go:build linux

package universalbackup

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

// Full archives have a separate suffix and directory. No legacy restore,
// import, export, or schedule can mistake them for an RFUB v1 archive.
var fullArchiveName = regexp.MustCompile(`^full-[0-9a-f]{32}\.rff$`)
var ErrFullSpace = errors.New("FULL_BACKUP_INSUFFICIENT_FREE_SPACE")
var ErrFullMemory = errors.New("FULL_BACKUP_INSUFFICIENT_MEMORY")

const fullSubdir = "full"
const fullReserve int64 = 64 << 20
const fullListingLimit = 256

type FullArchiveResult struct {
	Archive Archive `json:"archive"`
	FullResult
}
type FullProgress func(phase string, entries int, bytes int64)

func IsFullArchive(name string) bool { return fullArchiveName.MatchString(name) }

func (s Store) fullDir(create bool) (*os.File, error) {
	parent, e := s.dir(create)
	if e != nil {
		return nil, e
	}
	defer parent.Close()
	if create {
		if e = os.Mkdir(filepath.Join(fdPath(parent), fullSubdir), 0700); e != nil && !os.IsExist(e) {
			return nil, e
		}
		if e = parent.Sync(); e != nil {
			return nil, e
		}
	}
	child, e := openAt(parent, fullSubdir)
	if e != nil {
		return nil, e
	}
	defer child.Close()
	st, e := child.Stat()
	if e != nil {
		return nil, e
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() || st.Mode().Perm() != 0700 || raw.Uid != uint32(os.Geteuid()) {
		return nil, ErrStorage
	}
	a, e := mountID(parent)
	if e != nil {
		return nil, e
	}
	b, e := mountID(child)
	if e != nil || a != b {
		return nil, ErrStorage
	}
	return os.Open(fdPath(child))
}

func fullAvailableMemory(r io.Reader) (int64, error) {
	sc := bufio.NewScanner(io.LimitReader(r, 64<<10))
	var available, free int64
	seenAvailable := false
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		if f[0] != "MemAvailable:" && f[0] != "MemFree:" {
			continue
		}
		v, e := strconv.ParseInt(f[1], 10, 64)
		if e != nil || v < 0 || v > 1<<40 {
			return 0, ErrFullMemory
		}
		if f[0] == "MemAvailable:" {
			available = v * 1024
			seenAvailable = true
		} else {
			free = v * 1024
		}
	}
	if e := sc.Err(); e != nil {
		return 0, e
	}
	if !seenAvailable {
		available = free
	}
	if available < 32<<20 {
		return 0, ErrFullMemory
	}
	return available, nil
}
func fullBudget() (fb.Budget, error) {
	f, e := os.Open("/proc/meminfo")
	if e != nil {
		return fb.Budget{}, e
	}
	defer f.Close()
	mem, e := fullAvailableMemory(f)
	if e != nil {
		return fb.Budget{}, e
	}
	// Index metadata is conservatively charged by the codec. Keep a small
	// fraction of available RAM; payload buffers remain constant sized.
	metadata := mem / 8
	if metadata > 64<<20 {
		metadata = 64 << 20
	}
	return fb.Budget{Bytes: 1 << 40, Entries: int(metadata / 512), Metadata: metadata}, nil
}
func fullFree(d *os.File) (int64, error) {
	var fs syscall.Statfs_t
	if e := syscall.Fstatfs(int(d.Fd()), &fs); e != nil {
		return 0, e
	}
	blocks, size := uint64(fs.Bavail), uint64(fs.Bsize)
	if size == 0 || size > 1<<30 || blocks > uint64(1<<63-1)/size {
		return 0, ErrStorage
	}
	return int64(blocks * size), nil
}

type fullSpaceWriter struct {
	f, d  *os.File
	since int64
}

func (w *fullSpaceWriter) Write(p []byte) (int, error) {
	// Check before each MiB of output; maintain headroom even if another
	// process consumes disk space. ENOSPC remains a failure, never a success.
	if w.since == 0 || w.since+int64(len(p)) >= 1<<20 {
		free, e := fullFree(w.d)
		if e != nil {
			return 0, e
		}
		if free < fullReserve+(2<<20)+int64(len(p)) {
			return 0, ErrFullSpace
		}
		w.since = 0
	}
	n, e := w.f.Write(p)
	w.since += int64(n)
	return n, e
}
func (s Store) fullExclusions() ([]string, error) {
	d, e := s.dir(false)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	rel, e := filepath.Rel(s.Root, s.Dir)
	if e != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, ErrStorage
	}
	prefix := "opt/" + filepath.ToSlash(rel) + "/"
	out := []string{}
	// Keep profiles and schedules (including encrypted archive recovery keys
	// already in the root-only schedule store) inside the encrypted full copy.
	// Do not recursively copy existing archives, safety trees or scratch files.
	for {
		names, er := d.Readdirnames(128)
		for _, name := range names {
			if name == "profiles.json" || name == "schedules.json" {
				continue
			}
			out = append(out, prefix+name)
			if len(out) > 1024 {
				return nil, ErrLimit
			}
		}
		if er == io.EOF {
			break
		}
		if er != nil {
			return nil, er
		}
	}
	// /opt/tmp is volatile scratch space and may change during a live walk.
	// Omit it rather than weakening consistency checks for persistent files.
	out = append(out, "opt/tmp")
	sort.Strings(out)
	return out, nil
}
func (s Store) FullList() ([]Archive, error) {
	d, e := s.fullDir(false)
	if os.IsNotExist(e) {
		return []Archive{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	return fullList(d)
}
func fullList(d *os.File) ([]Archive, error) {
	if _, e := d.Seek(0, 0); e != nil {
		return nil, e
	}
	out := []Archive{}
	for {
		names, er := d.Readdirnames(128)
		for _, name := range names {
			if !IsFullArchive(name) {
				continue
			}
			if len(out) >= fullListingLimit {
				return nil, ErrLimit
			}
			f, e := privateFile(d, name)
			if e != nil {
				return nil, e
			}
			st, e := f.Stat()
			f.Close()
			if e != nil || st.Size() <= 0 {
				return nil, ErrStorage
			}
			out = append(out, Archive{name, st.Size(), st.ModTime()})
		}
		if er == io.EOF {
			break
		}
		if er != nil {
			return nil, er
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}
func (s Store) FullOpen(name string) (*os.File, error) {
	if !IsFullArchive(name) {
		return nil, ErrStorage
	}
	d, e := s.fullDir(false)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	return privateFile(d, name)
}
func (s Store) FullDelete(name string) error {
	if !IsFullArchive(name) {
		return ErrStorage
	}
	d, e := s.fullDir(false)
	if e != nil {
		return e
	}
	defer d.Close()
	f, e := privateFile(d, name)
	if e != nil {
		return e
	}
	f.Close()
	if e = os.Remove(filepath.Join(fdPath(d), name)); e != nil {
		return e
	}
	if e = d.Sync(); e != nil {
		return ErrPublishUncertain
	}
	return nil
}

func fullNotify(p FullProgress, phase string) fb.Progress {
	return func(n int, b int64) {
		if p != nil {
			p(phase, n, b)
		}
	}
}
func (s Store) FullCaptureLocal(ctx context.Context, key string, native []byte, p FullProgress) (FullArchiveResult, error) {
	b, e := fullBudget()
	if e != nil {
		return FullArchiveResult{}, e
	}
	return s.captureFullLocal(ctx, key, native, b, p)
}
func (s Store) captureFullLocal(ctx context.Context, key string, native []byte, b fb.Budget, p FullProgress) (FullArchiveResult, error) {
	var zero FullArchiveResult
	if !ValidKey(key) {
		return zero, ErrEncryption
	}
	if len(native) == 0 || !validNativeConfig(native) {
		return zero, ErrNativeConfig
	}
	if _, e := b.EnvelopeLimit(); e != nil {
		return zero, e
	}
	if e := ctx.Err(); e != nil {
		return zero, e
	}
	d, e := s.fullDir(true)
	if e != nil {
		return zero, e
	}
	defer d.Close()
	list, e := fullList(d)
	if e != nil {
		return zero, e
	}
	if len(list) >= fullListingLimit {
		return zero, ErrLimit
	}
	free, e := fullFree(d)
	if e != nil {
		return zero, e
	}
	if free < 2*fullReserve {
		return zero, ErrFullSpace
	}
	// Prepare destination and exclusion inventory before opening the source.
	excludes, e := s.fullExclusions()
	if e != nil {
		return zero, e
	}
	root, e := openRoot(s.Root)
	if e != nil {
		return zero, e
	}
	defer root.Close()
	sameRoot := func() error {
		now, e := openRoot(s.Root)
		if e != nil {
			return e
		}
		defer now.Close()
		a, e := root.Stat()
		if e != nil {
			return e
		}
		z, e := now.Stat()
		if e != nil || !os.SameFile(a, z) {
			return ErrSource
		}
		x, e := mountID(root)
		if e != nil {
			return e
		}
		y, e := mountID(now)
		if e != nil || x != y {
			return ErrSource
		}
		return nil
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	name, e := randomName("full-", ".rff")
	if e != nil {
		return zero, e
	}
	f, e := os.CreateTemp(fdPath(d), ".part-")
	if e != nil {
		return zero, e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	capture := fullNotify(p, "capture")
	capture(0, 0)
	r, e := captureFullRoot(ctx, root, &fullSpaceWriter{f: f, d: d}, key, fb.Options{Budget: b, Exclude: excludes, Native: native, Progress: capture}, sameRoot)
	if e != nil {
		return zero, e
	}
	if e = f.Sync(); e != nil {
		return zero, e
	}
	if _, e = f.Seek(0, 0); e != nil {
		return zero, e
	}
	verify := fullNotify(p, "verify")
	verify(0, 0)
	checked, e := FullVerify(ctx, f, key, b, verify)
	if e != nil {
		return zero, e
	}
	if checked != r {
		return zero, ErrSource
	}
	if e = sameRoot(); e != nil {
		return zero, e
	}
	now, e := s.fullDir(false)
	if e != nil {
		return zero, e
	}
	defer now.Close()
	a, e := d.Stat()
	if e != nil {
		return zero, e
	}
	z, e := now.Stat()
	if e != nil || !os.SameFile(a, z) {
		return zero, ErrStorage
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	st, e := f.Stat()
	if e != nil {
		return zero, e
	}
	target := filepath.Join(fdPath(d), name)
	if e = os.Link(f.Name(), target); e != nil {
		return zero, e
	}
	if e = os.Remove(f.Name()); e != nil {
		return zero, ErrPublishUncertain
	}
	if e = d.Sync(); e != nil {
		return zero, ErrPublishUncertain
	}
	return FullArchiveResult{Archive: Archive{name, st.Size(), st.ModTime()}, FullResult: checked}, nil
}
func (s Store) FullVerifyLocal(ctx context.Context, name, key string, p FullProgress) (FullArchiveResult, error) {
	var zero FullArchiveResult
	if !ValidKey(key) {
		return zero, ErrEncryption
	}
	b, e := fullBudget()
	if e != nil {
		return zero, e
	}
	f, e := s.FullOpen(name)
	if e != nil {
		return zero, e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return zero, e
	}
	verify := fullNotify(p, "verify")
	verify(0, 0)
	r, e := FullVerify(ctx, f, key, b, verify)
	if e != nil {
		return zero, e
	}
	after, e := f.Stat()
	if e != nil || !same(before, after) {
		return zero, ErrSource
	}
	// Check that the verified inode is still the published archive.
	again, e := s.FullOpen(name)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	current, e := again.Stat()
	if e != nil || !same(before, current) {
		return zero, ErrSource
	}
	return FullArchiveResult{Archive: Archive{name, before.Size(), before.ModTime()}, FullResult: r}, nil
}
func FullErrorCode(e error) string {
	switch {
	case errors.Is(e, context.Canceled):
		return "BACKUP_CANCELLED"
	case errors.Is(e, context.DeadlineExceeded):
		return "BACKUP_TIMEOUT"
	case errors.Is(e, ErrFullSpace), errors.Is(e, syscall.ENOSPC):
		return "FULL_BACKUP_INSUFFICIENT_FREE_SPACE"
	case errors.Is(e, ErrFullMemory):
		return "FULL_BACKUP_INSUFFICIENT_MEMORY"
	case errors.Is(e, fb.ErrBudget), errors.Is(e, ErrLimit):
		return "FULL_BACKUP_RESOURCE_BUDGET"
	case errors.Is(e, ErrEncryption):
		return "BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE"
	case errors.Is(e, ErrNativeConfig):
		return "BACKUP_KEENETICOS_CONFIG_UNAVAILABLE"
	case errors.Is(e, ErrPublishUncertain):
		return "BACKUP_PUBLICATION_UNCERTAIN"
	case errors.Is(e, ErrStorage), os.IsNotExist(e):
		return "BACKUP_STORAGE_OR_PATH_UNAVAILABLE"
	case errors.Is(e, fb.ErrInvalid), errors.Is(e, ErrSource):
		return "FULL_BACKUP_INVALID_OR_CHANGED"
	default:
		return "FULL_BACKUP_FAILED"
	}
}

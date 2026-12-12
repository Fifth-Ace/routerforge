//go:build linux

package universalbackup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

const MaxArchives = 16
const MaxProfiles = 32

var validArchive = regexp.MustCompile(`^backup-[0-9a-f]{32}\.(tar\.gz|rfub)$`)
var validProfile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)
var ErrStorage = errors.New("BACKUP_STORAGE_UNAVAILABLE")

type Archive struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created_at"`
}
type Profile struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}
type Result struct {
	Archive  Archive  `json:"archive"`
	SHA256   string   `json:"sha256"`
	Files    int      `json:"files"`
	Bytes    int64    `json:"bytes"`
	Skipped  int      `json:"skipped"`
	Excluded int      `json:"excluded"`
	Examples []string `json:"skip_examples,omitempty"`
}
type Store struct{ Root, Dir string }

// Walk from the pinned Entware root. A fresh installation need not already
// contain var/lib/routerforge. Read-only calls never create directories.
// Never follow a child symlink or cross a mount boundary, even during creation.
func (s Store) dir(create bool) (*os.File, error) {
	if !filepath.IsAbs(s.Root) || filepath.Clean(s.Root) != s.Root || filepath.Clean(s.Dir) != s.Dir || !within(s.Root, s.Dir) || s.Root == s.Dir {
		return nil, ErrStorage
	}
	base, e := openRoot(s.Root)
	if e != nil {
		return nil, e
	}
	rootID, e := mountID(base)
	if e != nil {
		base.Close()
		return nil, e
	}
	parent := base
	defer func() { parent.Close() }()
	parts := strings.Split(strings.TrimPrefix(s.Dir, s.Root+"/"), "/")
	for i, part := range parts {
		last := i == len(parts)-1
		if create {
			// Native Entware ancestors may belong to another UID (for example /opt/var).
			// Root can traverse them; the private leaf is still owner-checked below.
			st, e := parent.Stat()
			if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
				return nil, ErrStorage
			}
			raw, ok := st.Sys().(*syscall.Stat_t)
			if !ok || (os.Geteuid() != 0 && raw.Uid != uint32(os.Geteuid())) {
				return nil, ErrStorage
			}
		}
		f, e := openAt(parent, part)
		if os.IsNotExist(e) && create {
			mode := os.FileMode(0755)
			if last {
				mode = 0700
			}
			if e = os.Mkdir(filepath.Join(fdPath(parent), part), mode); e != nil && !os.IsExist(e) {
				return nil, e
			}
			f, e = openAt(parent, part)
		}
		if e != nil {
			return nil, e
		}
		st, e := f.Stat()
		id, mountErr := mountID(f)
		if e != nil || !st.IsDir() || mountErr != nil || id != rootID {
			f.Close()
			return nil, ErrStorage
		}
		if last {
			raw, ok := st.Sys().(*syscall.Stat_t)
			if !ok || raw.Uid != uint32(os.Geteuid()) || st.Mode().Perm() != 0700 {
				f.Close()
				return nil, ErrStorage
			}
		}
		parent.Close()
		parent = f
	}
	return os.Open(fdPath(parent))
}
func (s Store) archives(d *os.File) ([]Archive, error) {
	out := []Archive{}
	if _, e := d.Seek(0, 0); e != nil {
		return nil, e
	}
	entries, e := d.Readdirnames(256)
	if e != nil && e != io.EOF {
		return nil, e
	}
	if len(entries) >= 256 {
		return nil, ErrLimit
	}
	for _, name := range entries {
		if !validArchive.MatchString(name) {
			continue
		}
		f, e := privateFile(d, name)
		if e != nil {
			return nil, e
		}
		st, e := f.Stat()
		f.Close()
		if e != nil {
			return nil, e
		}
		out = append(out, Archive{name, st.Size(), st.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}
func privateFile(d *os.File, name string) (*os.File, error) {
	f, e := openAt(d, name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return nil, ErrStorage
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || raw.Uid != uint32(os.Geteuid()) || raw.Nlink != 1 {
		return nil, ErrStorage
	}
	id, e := mountID(f)
	if e != nil {
		return nil, e
	}
	dirID, e := mountID(d)
	if e != nil || id != dirID {
		return nil, ErrStorage
	}
	return os.Open(fdPath(f))
}
func (s Store) List() ([]Archive, error) {
	d, e := s.dir(false)
	if os.IsNotExist(e) {
		return []Archive{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	return s.archives(d)
}
func (s Store) Profiles() ([]Profile, error) {
	d, e := s.dir(false)
	if os.IsNotExist(e) {
		return []Profile{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	return s.profiles(d)
}
func (s Store) profiles(d *os.File) ([]Profile, error) {
	f, e := privateFile(d, "profiles.json")
	if os.IsNotExist(e) {
		return []Profile{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 1<<20+1))
	var out []Profile
	if e != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &out) != nil || len(out) > MaxProfiles {
		return nil, ErrStorage
	}
	ids := map[string]bool{}
	for i := range out {
		p, e := s.validate(out[i])
		if e != nil || ids[p.ID] {
			return nil, ErrStorage
		}
		ids[p.ID] = true
		out[i] = p
	}
	return out, nil
}
func (s Store) validate(p Profile) (Profile, error) {
	p.Name = strings.TrimSpace(p.Name)
	if !validProfile.MatchString(p.ID) || p.Name == "" || len(p.Name) > 120 || strings.ContainsAny(p.Name, "\x00\r\n") {
		return p, ErrSource
	}
	paths, e := Normalize(s.Root, p.Paths, s.Dir)
	p.Paths = paths
	return p, e
}

// Caller serializes profile mutations with other store operations.
func (s Store) SaveProfile(p Profile, remove bool) error {
	d, e := s.dir(!remove)
	if e != nil {
		return e
	}
	defer d.Close()
	rows, e := s.profiles(d)
	if e != nil {
		return e
	}
	if !validProfile.MatchString(p.ID) {
		return ErrSource
	}
	if !remove {
		p, e = s.validate(p)
		if e != nil {
			return e
		}
	}
	out := []Profile{}
	for _, r := range rows {
		if r.ID != p.ID {
			out = append(out, r)
		}
	}
	if !remove {
		out = append(out, p)
	}
	if len(out) > MaxProfiles {
		return ErrLimit
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(fdPath(d), ".profiles-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), filepath.Join(fdPath(d), "profiles.json")); e != nil {
		return e
	}
	return d.Sync()
}
func archiveResult(name string, st os.FileInfo, m Manifest, digest string) Result {
	return Result{Archive: Archive{name, st.Size(), st.ModTime()}, SHA256: digest, Files: len(m.Entries), Bytes: m.Bytes, Skipped: m.Skipped, Excluded: m.Excluded, Examples: m.Examples}
}
func verifyFile(ctx context.Context, f *os.File, name, key string) (Result, error) {
	r, _, e := inspectFile(ctx, f, name, key, nil)
	return r, e
}
func inspectFile(ctx context.Context, f *os.File, name, key string, visit func(Entry, io.Reader) error) (Result, Manifest, error) {
	var r Result
	var m Manifest
	before, e := f.Stat()
	if e != nil {
		return r, m, e
	}
	if before.Size() > MaxArchiveBytes {
		return r, m, ErrLimit
	}
	if _, e = f.Seek(0, 0); e != nil {
		return r, m, e
	}
	hash := sha256.New()
	if e = ctx.Err(); e != nil {
		return r, m, e
	}
	var input io.Reader = contextReader{ctx, io.TeeReader(f, hash)}
	if Encrypted(name) {
		input, e = newEnvelopeReader(input, key)
		if e != nil {
			if ctx.Err() != nil {
				return r, m, ctx.Err()
			}
			return r, m, e
		}
	} else if key != "" {
		return r, m, ErrEncryption
	}
	m, e = verifyVisit(ctx, input, visit, Encrypted(name))
	if e != nil {
		if ctx.Err() != nil {
			return r, m, ctx.Err()
		}
		if Encrypted(name) && visit == nil {
			return r, m, ErrEncryption
		}
		return r, m, e
	}
	after, e := f.Stat()
	if e != nil || !same(before, after) {
		return r, m, ErrSource
	}
	return archiveResult(name, after, m, hex.EncodeToString(hash.Sum(nil))), m, nil
}
func Encrypted(name string) bool {
	return validArchive.MatchString(name) && strings.HasSuffix(name, ".rfub")
}
func (s Store) Capture(ctx context.Context, paths []string, progress Progress) (Result, error) {
	return s.capture(ctx, paths, "", nil, nil, progress)
}
func (s Store) CaptureEncrypted(ctx context.Context, paths []string, key string, progress Progress) (Result, error) {
	if !ValidKey(key) {
		return Result{}, ErrEncryption
	}
	return s.capture(ctx, paths, key, nil, nil, progress)
}
func (s Store) capture(ctx context.Context, paths []string, key string, nativeReader, startupReader func(context.Context) ([]byte, error), progress Progress) (Result, error) {
	var r Result
	d, e := s.dir(true)
	if e != nil {
		return r, e
	}
	defer d.Close()
	rows, e := s.archives(d)
	if e != nil {
		return r, e
	}
	if len(rows) >= MaxArchives {
		return r, ErrLimit
	}
	// Preserve 32 MiB for normal router operation. Check throughout writing.
	var fs syscall.Statfs_t
	if e = syscall.Statfs(fdPath(d), &fs); e != nil || uint64(fs.Bavail)*uint64(fs.Bsize) < 32<<20 {
		return r, ErrStorage
	}
	f, e := os.CreateTemp(fdPath(d), ".capture-")
	if e != nil {
		return r, e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	var random [16]byte
	if _, e = rand.Read(random[:]); e != nil {
		return r, e
	}
	name := "backup-" + hex.EncodeToString(random[:]) + ".tar.gz"
	var dst io.Writer = &spaceWriter{f: f, dir: fdPath(d)}
	var enc *envelopeWriter
	if key != "" {
		name = "backup-" + hex.EncodeToString(random[:]) + ".rfub"
		enc, e = newEnvelopeWriter(dst, key)
		if e != nil {
			return r, e
		}
		dst = enc
		defer clear(enc.buf)
	}
	var native []byte
	if nativeReader != nil {
		if enc == nil {
			return r, ErrEncryption
		}
		native, e = nativeReader(ctx)
		defer clear(native)
		if e != nil {
			return r, e
		}
		if !validNativeConfig(native) {
			return r, ErrNativeConfig
		}
	}
	var startup []byte
	if startupReader != nil {
		if enc == nil {
			return r, ErrEncryption
		}
		startup, e = startupReader(ctx)
		defer clear(startup)
		if e != nil {
			return r, e
		}
		if !validNativeConfig(startup) {
			return r, ErrNativeConfig
		}
	}
	_, e = captureArchiveWithNative(ctx, dst, s.Root, s.Dir, paths, native, startup, progress)
	clear(native)
	clear(startup)
	if e == nil && enc != nil {
		e = enc.Close()
	}
	if e != nil {
		return r, e
	}
	if e = f.Sync(); e != nil {
		return r, e
	}
	r, e = verifyFile(ctx, f, name, key)
	if e != nil {
		return r, e
	}
	if e = ctx.Err(); e != nil {
		return r, e
	}
	target := filepath.Join(fdPath(d), name)
	if e = os.Link(f.Name(), target); e != nil {
		return r, e
	}
	if e = os.Remove(f.Name()); e != nil {
		return r, e
	}
	if e = d.Sync(); e != nil {
		return r, e
	}
	return r, nil
}

type spaceWriter struct {
	f     *os.File
	dir   string
	since int
	total int64
}

func (w *spaceWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > MaxArchiveBytes-w.total {
		return 0, ErrLimit
	}
	if w.since == 0 || w.since >= 1<<20 {
		var fs syscall.Statfs_t
		if e := syscall.Statfs(w.dir, &fs); e != nil || uint64(fs.Bavail)*uint64(fs.Bsize) < uint64(32<<20)+uint64(len(p)) {
			return 0, ErrStorage
		}
		w.since = 1
	}
	n, e := w.f.Write(p)
	w.since += n
	w.total += int64(n)
	return n, e
}
func (s Store) Verify(ctx context.Context, name string) (Result, error) {
	return s.VerifyKey(ctx, name, "")
}
func (s Store) VerifyKey(ctx context.Context, name, key string) (Result, error) {
	var r Result
	if !validArchive.MatchString(name) {
		return r, ErrSource
	}
	d, e := s.dir(false)
	if e != nil {
		return r, e
	}
	defer d.Close()
	f, e := privateFile(d, name)
	if e != nil {
		return r, e
	}
	defer f.Close()
	return verifyFile(ctx, f, name, key)
}
func (s Store) Delete(name string) error {
	if !validArchive.MatchString(name) {
		return ErrSource
	}
	d, e := s.dir(false)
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
	return d.Sync()
}

// Open is for the authenticated download handler only. No path is accepted.
func (s Store) Open(name string) (*os.File, error) {
	if !validArchive.MatchString(name) {
		return nil, ErrSource
	}
	d, e := s.dir(false)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	return privateFile(d, name)
}

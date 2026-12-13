//go:build linux

// Package universalbackup implements bounded, descriptor-relative backup of
// Entware files. Capture itself does not activate or modify live configuration.
package universalbackup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
)

const (
	MaxBytes     int64 = 2 << 30
	MaxEntries         = 8192
	MaxPaths           = 64
	manifestName       = "RF-BACKUP-MANIFEST.json"
	// Linux O_PATH: inspect a descriptor before opening it for actual IO.
	oPath = 0x200000
)

var ErrLimit = errors.New("BACKUP_LIMIT")
var ErrSource = errors.New("BACKUP_SOURCE_UNAVAILABLE_OR_CHANGED")

type Entry struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Mode      int64  `json:"mode"`
	Directory bool   `json:"directory,omitempty"`
}
type Manifest struct {
	Schema   int       `json:"schema"`
	Created  time.Time `json:"created_at"`
	Paths    []string  `json:"paths"`
	Entries  []Entry   `json:"entries"`
	Bytes    int64     `json:"bytes"`
	Skipped  int       `json:"skipped"`
	Excluded int       `json:"excluded"`
	Examples []string  `json:"skip_examples,omitempty"`
}
type Progress func(files int, bytes int64)

func within(parent, child string) bool {
	return parent == child || strings.HasPrefix(child, parent+"/")
}

// Normalize accepts only literal paths rooted in /opt (or the explicit test
// root). No shell globbing, traversal, mount selection, or implicit fallback.
func Normalize(root string, paths []string, exclude string) ([]string, error) {
	if len(paths) == 0 || len(paths) > MaxPaths {
		return nil, ErrLimit
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if !utf8.ValidString(p) || len(p) > 512 || strings.ContainsAny(p, "\\\x00\r\n") || p != filepath.Clean(p) || !within(root, p) || within(exclude, p) || within(filepath.Join(root, currentSwapWork), p) || within(filepath.Join(root, keeneticrci.StateRelative), p) || within(filepath.Join(root, keeneticrci.GatewayStateRelative), p) {
			return nil, ErrSource
		}
		out = append(out, p)
	}
	sort.Strings(out)
	compact := out[:0]
	for _, p := range out {
		covered := false
		for _, parent := range compact {
			if within(parent, p) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		compact = append(compact, p)
	}
	return compact, nil
}
func fdPath(f *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", f.Fd()) }
func mountID(f *os.File) (string, error) {
	raw, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
	if e != nil {
		return "", e
	}
	for _, s := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(s, "mnt_id:") {
			id := strings.TrimSpace(strings.TrimPrefix(s, "mnt_id:"))
			if id != "" {
				return id, nil
			}
		}
	}
	return "", ErrSource
}
func openAt(parent *os.File, name string) (*os.File, error) {
	fd, e := syscall.Openat(int(parent.Fd()), name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(fd), name), nil
}

// All components of the absolute root are opened without following symlinks.
func openRoot(root string) (*os.File, error) {
	start := "/"
	if within("/opt", root) {
		// /opt is installed by the router administrator and may be a symlink.
		// No other path component is allowed to follow a symlink.
		resolved, e := filepath.EvalSymlinks("/opt")
		if e != nil || resolved == "/" || within("/proc", resolved) || within("/sys", resolved) || within("/dev", resolved) {
			return nil, ErrSource
		}
		start = resolved
		root = strings.TrimPrefix(root, "/opt")
	}
	fd, e := syscall.Open(start, oPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), "/")
	for _, n := range strings.Split(strings.TrimPrefix(root, "/"), "/") {
		if n == "" {
			continue
		}
		next, e := openAt(f, n)
		f.Close()
		if e != nil {
			return nil, e
		}
		f = next
		st, e := f.Stat()
		if e != nil || !st.IsDir() {
			f.Close()
			return nil, ErrSource
		}
	}
	return f, nil
}
func same(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}
func permittedName(name string) bool {
	return utf8.ValidString(name) && len(name) <= 512 && !strings.ContainsAny(name, "\\\x00\r\n") && name == path.Clean(name) && name != "." && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") && name != ".."
}

type writer struct {
	ctx                  context.Context
	tar                  *tar.Writer
	m                    *Manifest
	root, exclude, mount string
	seen                 map[string]bool
	visited              int
	progress             Progress
}

func (w *writer) skip(name string, excluded bool) {
	if excluded {
		w.m.Excluded++
	} else {
		w.m.Skipped++
		if len(w.m.Examples) < 20 {
			w.m.Examples = append(w.m.Examples, name)
		}
	}
}
func (w *writer) visit(f *os.File, relative string, depth int) error {
	if e := w.ctx.Err(); e != nil {
		return e
	}
	w.visited++
	if w.visited > MaxEntries || depth > 128 {
		return ErrLimit
	}
	full := filepath.Join(w.root, relative)
	if within(w.exclude, full) || within(filepath.Join(w.root, currentSwapWork), full) || within(filepath.Join(w.root, keeneticrci.StateRelative), full) || within(filepath.Join(w.root, keeneticrci.GatewayStateRelative), full) {
		w.skip(relative, true)
		return nil
	}
	name := path.Join("opt", relative)
	if !permittedName(name) {
		return ErrSource
	}
	if w.seen[name] {
		return ErrSource
	}
	w.seen[name] = true
	id, e := mountID(f)
	if e != nil {
		return e
	}
	if id != w.mount {
		w.skip(relative, false)
		return nil
	}
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		w.skip(relative, false)
		return nil
	}
	// Reopen the already inspected inode, never a user-controlled pathname.
	data, e := os.Open(fdPath(f))
	if e != nil {
		return e
	}
	defer data.Close()
	actual, e := data.Stat()
	if e != nil || !same(info, actual) {
		return ErrSource
	}
	hdr := &tar.Header{Name: name, Mode: int64(info.Mode().Perm()), ModTime: info.ModTime(), Format: tar.FormatPAX}
	if info.IsDir() {
		hdr.Typeflag = tar.TypeDir
		hdr.Name += "/"
		if e = w.tar.WriteHeader(hdr); e != nil {
			return e
		}
		w.m.Entries = append(w.m.Entries, Entry{Path: name, Mode: hdr.Mode, Directory: true})
		for {
			children, e := data.Readdirnames(128)
			for _, child := range children {
				if !permittedName(child) || strings.Contains(child, "/") {
					return ErrSource
				}
				next, e := openAt(f, child)
				if e != nil {
					return e
				}
				e = w.visit(next, path.Join(relative, child), depth+1)
				next.Close()
				if e != nil {
					return e
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
		}
	} else {
		if info.Size() < 0 || info.Size() > MaxBytes-w.m.Bytes {
			return ErrLimit
		}
		hdr.Typeflag = tar.TypeReg
		hdr.Size = info.Size()
		if e = w.tar.WriteHeader(hdr); e != nil {
			return e
		}
		h := sha256.New()
		output := &progressWriter{w: io.MultiWriter(w.tar, h), base: w.m.Bytes, entries: len(w.m.Entries), progress: w.progress}
		n, e := io.CopyN(output, contextReader{w.ctx, data}, info.Size())
		if e != nil {
			if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
				return ErrSource
			}
			return e
		}
		if n != info.Size() {
			return ErrSource
		}
		var extra [1]byte
		if n, e := data.Read(extra[:]); n != 0 || e != io.EOF {
			return ErrSource
		}
		w.m.Bytes += n
		w.m.Entries = append(w.m.Entries, Entry{Path: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Mode: hdr.Mode})
	}
	after, e := f.Stat()
	if e != nil || !same(info, after) {
		return ErrSource
	}
	if w.progress != nil {
		w.progress(len(w.m.Entries), w.m.Bytes)
	}
	return nil
}

type progressWriter struct {
	w                       io.Writer
	base, written, reported int64
	entries                 int
	progress                Progress
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, e := p.w.Write(b)
	p.written += int64(n)
	if p.progress != nil && p.written-p.reported >= 1<<20 {
		p.progress(p.entries, p.base+p.written)
		p.reported = p.written
	}
	return n, e
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}

// Capture streams a standard tar.gz, placing a bounded manifest last. The
// caller owns atomic publication and must verify the archive before publishing.
func Capture(ctx context.Context, dst io.Writer, root, exclude string, paths []string, progress Progress) (Manifest, error) {
	return captureArchive(ctx, dst, root, exclude, paths, nil, progress)
}

// Native configuration may only be supplied by the encrypted Store path.
func captureArchive(ctx context.Context, dst io.Writer, root, exclude string, paths []string, native []byte, progress Progress) (Manifest, error) {
	return captureArchiveWithNative(ctx, dst, root, exclude, paths, native, nil, progress)
}
func captureArchiveWithNative(ctx context.Context, dst io.Writer, root, exclude string, paths []string, native, startup []byte, progress Progress) (Manifest, error) {
	m := Manifest{Schema: 1, Created: time.Now().UTC(), Entries: []Entry{}}
	var e error
	if native != nil {
		if !validNativeConfig(native) {
			return m, ErrNativeConfig
		}
		m.Schema = 2
	}
	if startup != nil {
		if !validNativeConfig(startup) {
			return m, ErrNativeConfig
		}
		m.Schema = 3
	}
	if len(paths) > 0 || native == nil && startup == nil {
		m.Paths, e = Normalize(root, paths, exclude)
		if e != nil {
			return m, e
		}
	}
	base, e := openRoot(root)
	if e != nil {
		return m, e
	}
	defer base.Close()
	mount, e := mountID(base)
	if e != nil {
		return m, e
	}
	gz, e := gzip.NewWriterLevel(dst, gzip.BestSpeed)
	if e != nil {
		return m, e
	}
	tw := tar.NewWriter(gz)
	w := writer{ctx: ctx, tar: tw, m: &m, root: root, exclude: exclude, mount: mount, seen: map[string]bool{}, progress: progress}
	for _, p := range m.Paths {
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return m, e
		}
		f := base
		if rel != "." {
			for _, part := range strings.Split(rel, "/") {
				next, e := openAt(f, part)
				if f != base {
					f.Close()
				}
				if e != nil {
					return m, e
				}
				f = next
				id, e := mountID(f)
				if e != nil || id != mount {
					f.Close()
					return m, ErrSource
				}
			}
		}
		before := len(m.Entries)
		e = w.visit(f, rel, 0)
		if f != base {
			f.Close()
		}
		if e != nil {
			return m, e
		}
		if len(m.Entries) == before {
			return m, ErrSource
		}
	}
	for _, cfg := range []struct {
		name string
		data []byte
	}{{NativeConfigPath, native}, {NativeStartupConfigPath, startup}} {
		if cfg.data == nil {
			continue
		}
		if e = ctx.Err(); e != nil {
			return m, e
		}
		if len(m.Entries) >= MaxEntries || int64(len(cfg.data)) > MaxBytes-m.Bytes {
			return m, ErrLimit
		}
		if e = tw.WriteHeader(&tar.Header{Name: cfg.name, Mode: 0600, Size: int64(len(cfg.data)), Typeflag: tar.TypeReg}); e != nil {
			return m, e
		}
		if _, e = tw.Write(cfg.data); e != nil {
			return m, e
		}
		digest := sha256.Sum256(cfg.data)
		m.Entries = append(m.Entries, Entry{Path: cfg.name, Size: int64(len(cfg.data)), Mode: 0600, SHA256: hex.EncodeToString(digest[:])})
		m.Paths = append(m.Paths, cfg.name)
		m.Bytes += int64(len(cfg.data))
		if progress != nil {
			progress(len(m.Entries), m.Bytes)
		}
	}
	if len(m.Entries) == 0 {
		return m, ErrSource
	}
	raw, e := json.Marshal(m)
	if e != nil || len(raw) > 6<<20 {
		return m, ErrLimit
	}
	if e = tw.WriteHeader(&tar.Header{Name: manifestName, Mode: 0600, Size: int64(len(raw)), Typeflag: tar.TypeReg}); e != nil {
		return m, e
	}
	if _, e = tw.Write(raw); e != nil {
		return m, e
	}
	if e = tw.Close(); e != nil {
		return m, e
	}
	if e = gz.Close(); e != nil {
		return m, e
	}
	return m, nil
}

// Verify streams the archive, enforcing the same limits and comparing every
// regular file's hash and metadata with the final manifest. It never extracts.
func Verify(ctx context.Context, src io.Reader) (Manifest, error) {
	return verifyVisit(ctx, src, nil, false)
}

// A visitor may consume regular-file data before final authentication; only
// use it with private, disposable staging, never live files. The archive is
// accepted only after the terminal manifest and both stream trailers match.
func verifyVisit(ctx context.Context, src io.Reader, visit func(Entry, io.Reader) error, allowNative bool) (Manifest, error) {
	var m Manifest
	buffer := bufio.NewReader(src)
	gz, e := gzip.NewReader(buffer)
	if e != nil {
		return m, e
	}
	defer gz.Close()
	gz.Multistream(false)
	tr := tar.NewReader(contextReader{ctx, gz})
	entries := []Entry{}
	seen := map[string]bool{}
	var total int64
	found := false
	nativeFound := false
	startupFound := false
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return m, e
		}
		if found {
			return m, ErrSource
		}
		if h.Name == manifestName {
			if h.Typeflag != tar.TypeReg || h.Size < 1 || h.Size > 6<<20 {
				return m, ErrLimit
			}
			raw, e := io.ReadAll(tr)
			if e != nil || json.Unmarshal(raw, &m) != nil {
				return m, ErrSource
			}
			found = true
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !permittedName(name) || !(within("opt", name) || allowNative && isNativePath(name)) || seen[name] || len(entries) >= MaxEntries || h.Mode < 0 || h.Mode > 0777 {
			return m, ErrSource
		}
		if isNativePath(name) {
			if h.Name != name || h.Typeflag != tar.TypeReg || h.Mode != 0600 || h.Size <= 0 || h.Size > MaxNativeConfigBytes {
				return m, ErrSource
			}
			if name == NativeConfigPath {
				nativeFound = true
			} else {
				startupFound = true
			}
		}
		seen[name] = true
		entry := Entry{Path: name, Mode: h.Mode}
		switch h.Typeflag {
		case tar.TypeDir:
			if h.Size != 0 {
				return m, ErrSource
			}
			entry.Directory = true
			if visit != nil {
				if e := visit(entry, nil); e != nil {
					return m, e
				}
			}
		case tar.TypeReg:
			if h.Size < 0 || h.Size > MaxBytes-total {
				return m, ErrLimit
			}
			hash := sha256.New()
			entry.Size = h.Size
			reader := &io.LimitedReader{R: io.TeeReader(tr, hash), N: h.Size}
			if isNativePath(name) {
				// The native entry is strictly bounded; validate its type and text
				// before making it available even in a private extraction tree.
				native := make([]byte, int(h.Size))
				_, err := io.ReadFull(reader, native)
				if err == nil && validNativeConfig(native) {
					if visit != nil {
						err = visit(entry, bytes.NewReader(native))
					}
				} else {
					err = ErrNativeConfig
				}
				clear(native)
				if err != nil {
					return m, err
				}
			} else if visit != nil {
				if e := visit(entry, reader); e != nil {
					return m, e
				}
			}
			_, e := io.Copy(io.Discard, reader)
			n := h.Size - reader.N
			if e != nil || n != h.Size {
				return m, ErrSource
			}
			entry.Size = n
			entry.SHA256 = hex.EncodeToString(hash.Sum(nil))
			total += n
		default:
			return m, ErrSource
		}
		entries = append(entries, entry)
	}
	// Consume the gzip trailer, detect checksum failures and unexpected data.
	var b [1]byte
	if n, e := gz.Read(b[:]); n != 0 || e != io.EOF {
		return m, ErrSource
	}
	if _, e := buffer.ReadByte(); e != io.EOF {
		return m, ErrSource
	}
	nativeMarkers, startupMarkers := 0, 0
	for _, p := range m.Paths {
		switch p {
		case NativeConfigPath:
			nativeMarkers++
		case NativeStartupConfigPath:
			startupMarkers++
		}
	}
	maxPaths, schema := MaxPaths, 1
	expectedNative, expectedStartup := 0, 0
	if nativeFound {
		maxPaths++
		schema = 2
		expectedNative = 1
	}
	if startupFound {
		maxPaths++
		schema = 3
		expectedStartup = 1
	}
	if !found || m.Schema != schema || nativeMarkers != expectedNative || startupMarkers != expectedStartup || m.Bytes != total || len(entries) == 0 || len(m.Entries) != len(entries) || m.Skipped < 0 || m.Excluded < 0 || len(m.Paths) == 0 || len(m.Paths) > maxPaths {
		return m, ErrSource
	}
	for i := range entries {
		if m.Entries[i] != entries[i] {
			return m, ErrSource
		}
	}
	return m, nil
}

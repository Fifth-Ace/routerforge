//go:build linux

// Package fullbackup is the streaming filesystem codec for UBR-7B. It neither
// publishes archives nor restores files. Callers must provide authenticated
// encryption and an independent destination; a live walk is not a snapshot.
package fullbackup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

const marker = "RF-ENTWARE-FULL-v1"
const footer = "RF-ENTWARE-FULL-RECEIPT-v1"
const oPath = 0x200000
const maxHeader = 256 << 10
const maxDepth = 128

var ErrInvalid = errors.New("FULL_BACKUP_INVALID_OR_CHANGED")
var ErrBudget = errors.New("FULL_BACKUP_RESOURCE_BUDGET")

type Budget struct {
	Bytes    int64 // logical regular-file bytes, including native config
	Entries  int   // all nodes, including omissions
	Metadata int64 // retained index budget, conservatively charged per entry
}

func (b Budget) valid() bool {
	return b.Bytes > 0 && b.Bytes <= 1<<40 && b.Entries > 0 && b.Entries <= 2000000 && b.Metadata >= 1024 && b.Metadata <= 1<<30
}

// EnvelopeLimit includes bounded tar framing and gzip overhead. The caller
// uses this value only for the new format, never the existing RFUB/RFOM limit.
func (b Budget) EnvelopeLimit() (int64, error) {
	if !b.valid() {
		return 0, ErrBudget
	}
	return b.Bytes + b.Bytes/100 + b.Metadata*4 + int64(b.Entries)*4096 + (16 << 20), nil
}

// Result is a filesystem receipt, never a claim of application consistency.
type Result struct {
	Entries     int    `json:"entries"`
	Bytes       int64  `json:"bytes"`
	Symlinks    int    `json:"symlinks"`
	Hardlinks   int    `json:"hardlinks"`
	Omitted     int    `json:"omitted"`
	Xattrs      int    `json:"xattrs"`
	Native      bool   `json:"native_config"`
	Consistency string `json:"consistency"`
}
type Progress func(entries int, bytes int64)
type Options struct {
	Budget Budget
	// Explicit exclusions are relative archive names (opt/...). Only these,
	// sockets, and nested mounts may be omitted; each omission is in the stream.
	Exclude []string
	// Already validated native config, if supplied by the existing UBR reader.
	Native   []byte
	Progress Progress
}

const nativeName = "keeneticos/running-config.txt"
const consistency = "live-filewise-not-snapshot"

func goodName(n string) bool {
	return utf8.ValidString(n) && len(n) <= 4096 && !strings.ContainsAny(n, "\\\x00\r\n") && path.Clean(n) == n && (n == "opt" || strings.HasPrefix(n, "opt/")) && strings.Count(n, "/") <= maxDepth
}
func goodTarget(n string) bool {
	return utf8.ValidString(n) && len(n) > 0 && len(n) <= 4096 && !strings.ContainsAny(n, "\x00\r\n")
}
func fdPath(f *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", f.Fd()) }
func openAt(f *os.File, n string) (*os.File, error) {
	fd, e := syscall.Openat(int(f.Fd()), n, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(fd), n), nil
}
func mount(f *os.File) (string, error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
	if e != nil {
		return "", e
	}
	for _, s := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(s, "mnt_id:") {
			v := strings.TrimSpace(strings.TrimPrefix(s, "mnt_id:"))
			if v != "" {
				return v, nil
			}
		}
	}
	return "", ErrInvalid
}
func stat(f *os.File) (os.FileInfo, *syscall.Stat_t, error) {
	s, e := f.Stat()
	if e != nil {
		return nil, nil, e
	}
	v, ok := s.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, nil, ErrInvalid
	}
	return s, v, nil
}
func unchanged(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	x, ok := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return ok && ok2 && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && x.Ctim == y.Ctim && x.Uid == y.Uid && x.Gid == y.Gid && x.Nlink == y.Nlink
}

// xattr syscall variants: never dereference a captured symlink.
func lxattr(p, n string, buf []byte, list bool) (int, error) {
	pp, e := syscall.BytePtrFromString(p)
	if e != nil {
		return 0, e
	}
	var bp uintptr
	if len(buf) > 0 {
		bp = uintptr(unsafe.Pointer(&buf[0]))
	}
	var r uintptr
	var errno syscall.Errno
	if list {
		r, _, errno = syscall.Syscall(syscall.SYS_LLISTXATTR, uintptr(unsafe.Pointer(pp)), bp, uintptr(len(buf)))
	} else {
		np, e := syscall.BytePtrFromString(n)
		if e != nil {
			return 0, e
		}
		r, _, errno = syscall.Syscall6(syscall.SYS_LGETXATTR, uintptr(unsafe.Pointer(pp)), uintptr(unsafe.Pointer(np)), bp, uintptr(len(buf)), 0, 0)
	}
	runtime.KeepAlive(buf)
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}
func xattrs(p string, link bool) (map[string]string, error) {
	list := func(b []byte) (int, error) {
		if link {
			return lxattr(p, "", b, true)
		}
		return syscall.Listxattr(p, b)
	}
	size, e := list(nil)
	if e != nil {
		return nil, e
	}
	if size == 0 {
		return nil, nil
	}
	if size < 0 || size > 65536 {
		return nil, ErrBudget
	}
	raw := make([]byte, size)
	n, e := list(raw)
	if e != nil || n != size || raw[n-1] != 0 {
		return nil, ErrInvalid
	}
	out := map[string]string{}
	total := 0
	for _, name := range strings.Split(string(raw[:n-1]), "\x00") {
		if name == "" {
			return nil, ErrInvalid
		}
		get := func(b []byte) (int, error) {
			if link {
				return lxattr(p, name, b, false)
			}
			return syscall.Getxattr(p, name, b)
		}
		l, e := get(nil)
		if e != nil || l < 0 || l > 65536 {
			return nil, ErrInvalid
		}
		total += l + len(name)
		if total > 65536 {
			return nil, ErrBudget
		}
		v := make([]byte, l)
		got, e := get(v)
		if e != nil || got != l {
			return nil, ErrInvalid
		}
		out["RF.x."+base64.RawURLEncoding.EncodeToString([]byte(name))] = base64.RawStdEncoding.EncodeToString(v)
	}
	return out, nil
}
func charge(b Budget, r Result, used *int64, h *tar.Header) error {
	cost := int64(512 + len(h.Name) + len(h.Linkname))
	for k, v := range h.PAXRecords {
		cost += int64(len(k) + len(v) + 64)
	}
	if cost > maxHeader || r.Entries >= b.Entries || h.Size < 0 || h.Size > b.Bytes-r.Bytes || cost > b.Metadata-*used {
		return ErrBudget
	}
	*used += cost
	return nil
}

type inode struct{ dev, ino uint64 }
type linkInfo struct {
	name         string
	count, total uint64
	info         os.FileInfo
}
type capture struct {
	ctx     context.Context
	tw      *tar.Writer
	opt     Options
	mnt     string
	r       Result
	used    int64
	links   map[inode]*linkInfo
	exclude map[string]bool
}

func captureFailure(stage, name string, err error) error {
	if err == nil {
		return nil
	}
	if name == "" {
		return fmt.Errorf("full capture %s: %w", stage, err)
	}
	return fmt.Errorf("full capture %s path=%q: %w", stage, name, err)
}

func (c *capture) header(h *tar.Header) error {
	if e := charge(c.opt.Budget, c.r, &c.used, h); e != nil {
		return e
	}
	if e := c.tw.WriteHeader(h); e != nil {
		return e
	}
	c.r.Entries++
	return nil
}
func (c *capture) omission(n, why string) error {
	h := &tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0600, Format: tar.FormatPAX, PAXRecords: map[string]string{"RF.omit": why}}
	if e := c.header(h); e != nil {
		return e
	}
	c.r.Omitted++
	return nil
}

func runtimePIDPath(name string) bool {
	clean := path.Clean(name)
	return clean == name &&
		(strings.HasPrefix(clean, "opt/var/run/") || strings.HasPrefix(clean, "opt/run/")) &&
		path.Base(clean) != "." && strings.HasSuffix(path.Base(clean), ".pid")
}

func (c *capture) visit(f, parent *os.File, name, leaf string) error {
	if e := c.ctx.Err(); e != nil {
		return captureFailure("cancelled", name, e)
	}
	if !goodName(name) {
		return captureFailure("path validation", name, ErrInvalid)
	}
	if c.exclude[name] {
		if e := c.omission(name, "explicit"); e != nil {
			return captureFailure("exclusion record", name, e)
		}
		return nil
	}
	id, e := mount(f)
	if e != nil {
		return captureFailure("mount lookup", name, e)
	}
	if id != c.mnt {
		if e := c.omission(name, "nested-mount"); e != nil {
			return captureFailure("nested-mount record", name, e)
		}
		return nil
	}
	st, v, e := stat(f)
	if e != nil {
		return captureFailure("stat", name, e)
	}
	if st.Mode()&os.ModeSocket != 0 {
		if e := c.omission(name, "socket"); e != nil {
			return captureFailure("socket omission record", name, e)
		}
		return nil
	}
	if st.Mode().IsRegular() && runtimePIDPath(name) {
		if e := c.omission(name, "runtime-pid"); e != nil {
			return captureFailure("runtime pid omission record", name, e)
		}
		return nil
	}
	if uint64(v.Uid) > 1<<31-1 || uint64(v.Gid) > 1<<31-1 {
		return captureFailure("owner metadata out of range", name, ErrInvalid)
	}
	h := &tar.Header{Name: name, Mode: int64(st.Mode().Perm()), Uid: int(v.Uid), Gid: int(v.Gid), ModTime: st.ModTime(), Format: tar.FormatPAX}
	if st.Mode()&os.ModeSetuid != 0 {
		h.Mode |= 04000
	}
	if st.Mode()&os.ModeSetgid != 0 {
		h.Mode |= 02000
	}
	if st.Mode()&os.ModeSticky != 0 {
		h.Mode |= 01000
	}
	link := st.Mode()&os.ModeSymlink != 0
	p := fdPath(f)
	if link {
		if parent == nil {
			return captureFailure("symlink parent unavailable", name, ErrInvalid)
		}
		p = filepath.Join(fdPath(parent), leaf)
	}
	h.PAXRecords, e = xattrs(p, link)
	if e != nil {
		return captureFailure("xattrs", name, e)
	}
	c.r.Xattrs += len(h.PAXRecords)
	switch {
	case link:
		if v.Nlink != 1 {
			return captureFailure(fmt.Sprintf("symlink link count nlink=%d", v.Nlink), name, ErrInvalid)
		}
		h.Typeflag = tar.TypeSymlink
		h.Linkname, e = os.Readlink(p)
		if e != nil {
			return captureFailure("symlink readlink", name, e)
		}
		if !goodTarget(h.Linkname) {
			return captureFailure("symlink target validation", name, ErrInvalid)
		}
		c.r.Symlinks++
		if e = c.header(h); e != nil {
			return captureFailure("symlink archive header", name, e)
		}
	case st.IsDir():
		h.Typeflag = tar.TypeDir
		if e = c.header(h); e != nil {
			return captureFailure("directory archive header", name, e)
		}
		d, e := os.Open(fdPath(f))
		if e != nil {
			return captureFailure("directory open", name, e)
		}
		defer d.Close()
		s, e := d.Stat()
		if e != nil {
			return captureFailure("directory stat", name, e)
		}
		if !unchanged(st, s) {
			return captureFailure("directory changed before enumeration", name, ErrInvalid)
		}
		for {
			names, er := d.Readdirnames(128)
			for _, n := range names {
				child := name + "/" + n
				if n == "." || n == ".." || strings.Contains(n, "/") {
					return captureFailure("invalid directory entry name", child, ErrInvalid)
				}
				next, e := openAt(f, n)
				if e != nil {
					return captureFailure("open child", child, e)
				}
				e = c.visit(next, f, child, n)
				next.Close()
				if e != nil {
					return e
				}
			}
			if er == io.EOF {
				break
			}
			if er != nil {
				return captureFailure("directory enumeration", name, er)
			}
		}
	case st.Mode().IsRegular():
		h.Typeflag = tar.TypeReg
		h.Size = st.Size()
		if v.Nlink > 1 {
			k := inode{uint64(v.Dev), uint64(v.Ino)}
			if old := c.links[k]; old != nil {
				if !unchanged(old.info, st) {
					return captureFailure("hardlink metadata changed", name, ErrInvalid)
				}
				old.count++
				h.Typeflag = tar.TypeLink
				h.Linkname = old.name
				h.Size = 0
				c.r.Hardlinks++
			} else {
				c.links[k] = &linkInfo{name, 1, uint64(v.Nlink), st}
			}
		}
		if e = c.header(h); e != nil {
			return captureFailure("file archive header", name, e)
		}
		if h.Typeflag == tar.TypeReg {
			d, e := os.Open(fdPath(f))
			if e != nil {
				return captureFailure("file open", name, e)
			}
			defer d.Close()
			s, e := d.Stat()
			if e != nil {
				return captureFailure("file stat before read", name, e)
			}
			if !unchanged(st, s) {
				return captureFailure("file changed before read", name, ErrInvalid)
			}
			n, e := io.CopyN(&fileProgress{w: c.tw, base: c.r.Bytes, entries: c.r.Entries, progress: c.opt.Progress}, reader{c.ctx, d}, h.Size)
			if e != nil {
				if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
					return captureFailure(fmt.Sprintf("file shortened while reading expected=%d copied=%d", h.Size, n), name, ErrInvalid)
				}
				return captureFailure("file read", name, e)
			}
			if n != h.Size {
				return captureFailure(fmt.Sprintf("file size mismatch expected=%d copied=%d", h.Size, n), name, ErrInvalid)
			}
			var b [1]byte
			k, readErr := d.Read(b[:])
			if k != 0 {
				return captureFailure("file grew while reading", name, ErrInvalid)
			}
			if readErr != io.EOF {
				return captureFailure(fmt.Sprintf("file EOF check failed error=%v", readErr), name, ErrInvalid)
			}
			c.r.Bytes += n
		}
	case st.Mode()&os.ModeNamedPipe != 0:
		h.Typeflag = tar.TypeFifo
		if e = c.header(h); e != nil {
			return captureFailure("FIFO archive header", name, e)
		}
	default:
		return captureFailure(fmt.Sprintf("unsupported special file mode=%s", st.Mode()), name, ErrInvalid)
	}
	s, e := f.Stat()
	if e != nil {
		return captureFailure("final descriptor stat", name, e)
	}
	if !unchanged(st, s) {
		return captureFailure("object changed during capture", name, ErrInvalid)
	}
	if parent != nil {
		next, e := openAt(parent, leaf)
		if e != nil {
			return captureFailure("path identity reopen", name, e)
		}
		s, e = next.Stat()
		next.Close()
		if e != nil {
			return captureFailure("path identity stat", name, e)
		}
		if !unchanged(st, s) {
			return captureFailure("path identity changed", name, ErrInvalid)
		}
	}
	if c.opt.Progress != nil {
		c.opt.Progress(c.r.Entries, c.r.Bytes)
	}
	return nil
}

type fileProgress struct {
	w                       io.Writer
	base, written, reported int64
	entries                 int
	progress                Progress
}

func (p *fileProgress) Write(b []byte) (int, error) {
	n, e := p.w.Write(b)
	p.written += int64(n)
	if p.progress != nil && p.written-p.reported >= 1<<20 {
		p.progress(p.entries, p.base+p.written)
		p.reported = p.written
	}
	return n, e
}

type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}
func record(t *tar.Writer, n string, v []byte) error {
	if e := t.WriteHeader(&tar.Header{Name: n, Mode: 0600, Typeflag: tar.TypeReg, Size: int64(len(v))}); e != nil {
		return e
	}
	_, e := t.Write(v)
	return e
}

// Capture takes a pinned, already inspected directory descriptor. It never follows
// symlinks or traverses nested mount IDs. On error there is no final receipt.
func Capture(ctx context.Context, root *os.File, dst io.Writer, opt Options) (Result, error) {
	gz, _ := gzip.NewWriterLevel(dst, gzip.BestSpeed)
	result, err := CaptureTar(ctx, root, gz, opt)
	if err != nil {
		return Result{}, err
	}
	return result, gz.Close()
}

// CaptureTar writes the validated full-backup payload independent of compression.
func CaptureTar(ctx context.Context, root *os.File, dst io.Writer, opt Options) (Result, error) {
	var zero Result
	if !opt.Budget.valid() || len(opt.Exclude) > 1024 || len(opt.Native) > 1<<20 {
		return zero, ErrBudget
	}
	ex := map[string]bool{}
	for _, p := range opt.Exclude {
		if !goodName(p) || p == "opt" || ex[p] {
			return zero, ErrInvalid
		}
		ex[p] = true
	}
	s, _, e := stat(root)
	if e != nil || !s.IsDir() {
		return zero, ErrInvalid
	}
	m, e := mount(root)
	if e != nil {
		return zero, e
	}
	tw := tar.NewWriter(dst)
	if e = record(tw, marker, []byte(consistency)); e != nil {
		return zero, e
	}
	c := capture{ctx: ctx, tw: tw, opt: opt, mnt: m, links: map[inode]*linkInfo{}, exclude: ex, r: Result{Consistency: consistency}}
	if e = c.visit(root, nil, "opt", ""); e != nil {
		return zero, e
	}
	links := make([]*linkInfo, 0, len(c.links))
	for _, l := range c.links {
		links = append(links, l)
	}
	sort.Slice(links, func(i, j int) bool { return links[i].name < links[j].name })
	for _, l := range links {
		if l.count != l.total {
			return zero, fmt.Errorf("full capture hardlink scope path=%q in_scope=%d nlink=%d: %w", l.name, l.count, l.total, ErrInvalid)
		}
	}
	if len(opt.Native) > 0 {
		h := &tar.Header{Name: nativeName, Mode: 0600, Typeflag: tar.TypeReg, Size: int64(len(opt.Native))}
		if e = c.header(h); e != nil {
			return zero, e
		}
		if _, e = tw.Write(opt.Native); e != nil {
			return zero, e
		}
		c.r.Bytes += h.Size
		c.r.Native = true
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	b, e := json.Marshal(c.r)
	if e != nil {
		return zero, e
	}
	if e = record(tw, footer, b); e != nil {
		return zero, e
	}
	if e = tw.Close(); e != nil {
		return zero, e
	}
	return c.r, nil
}

type node struct {
	kind     byte
	mode     int64
	uid, gid int
	mtime    int64
	attrs    string
}

func validHeader(h *tar.Header) (int, string, error) {
	if h.Mode < 0 || h.Mode > 07777 || h.Uid < 0 || h.Gid < 0 || int64(h.Uid) > 1<<31-1 || int64(h.Gid) > 1<<31-1 || h.Size < 0 || h.Devmajor != 0 || h.Devminor != 0 || h.Uname != "" || h.Gname != "" || len(h.Xattrs) > 0 {
		return 0, "", ErrInvalid
	}
	attrs := map[string]string{}
	omission := ""
	total := 0
	for k, v := range h.PAXRecords {
		switch k {
		case "path", "linkpath", "mtime", "size", "uid", "gid":
			continue
		case "RF.omit":
			omission = v
		default:
			if !strings.HasPrefix(k, "RF.x.") {
				return 0, "", ErrInvalid
			}
			n, e := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(k, "RF.x."))
			if e != nil || len(n) == 0 || len(n) > 255 || strings.ContainsRune(string(n), 0) {
				return 0, "", ErrInvalid
			}
			b, e := base64.RawStdEncoding.Strict().DecodeString(v)
			if e != nil {
				return 0, "", ErrInvalid
			}
			total += len(n) + len(b)
			if total > 65536 {
				return 0, "", ErrBudget
			}
			attrs[k] = v
		}
	}
	if omission != "" {
		if omission != "explicit" && omission != "nested-mount" && omission != "socket" && omission != "runtime-pid" {
			return 0, "", ErrInvalid
		}
		if h.Typeflag != tar.TypeReg || h.Size != 0 || h.Linkname != "" || len(attrs) != 0 {
			return 0, "", ErrInvalid
		}
		return 0, omission, nil
	}
	if _, ok := h.PAXRecords["RF.omit"]; ok {
		return 0, "", ErrInvalid
	}
	switch h.Typeflag {
	case tar.TypeReg:
		if h.Linkname != "" {
			return 0, "", ErrInvalid
		}
	case tar.TypeDir, tar.TypeFifo:
		if h.Size != 0 || h.Linkname != "" {
			return 0, "", ErrInvalid
		}
	case tar.TypeSymlink:
		if h.Size != 0 || !goodTarget(h.Linkname) {
			return 0, "", ErrInvalid
		}
	case tar.TypeLink:
		if h.Size != 0 || !goodName(h.Linkname) {
			return 0, "", ErrInvalid
		}
	default:
		return 0, "", ErrInvalid
	}
	return len(attrs), "", nil
}
func readRecord(tr *tar.Reader, h *tar.Header, n string, max int64) ([]byte, error) {
	if h.Name != n || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > max || h.Linkname != "" || len(h.PAXRecords) != 0 || h.Mode != 0600 || h.Uid != 0 || h.Gid != 0 {
		return nil, ErrInvalid
	}
	return io.ReadAll(tr)
}

// HasLegacyMarker distinguishes full captures from RFUB archives sharing
// the legacy encryption envelope. It is only a routing hint.
func HasLegacyMarker(src io.Reader) (bool, error) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return false, err
	}
	defer gz.Close()
	h, err := tar.NewReader(gz).Next()
	if err != nil {
		return false, err
	}
	return h.Name == marker, nil
}

// Verify parses the complete stream, including gzip checksum and physical EOF.
// A caller must also authenticate its encryption envelope to EOF.
func Verify(ctx context.Context, src io.Reader, b Budget, progress Progress) (Result, error) {
	return VerifyGzipEntries(ctx, src, b, progress, nil)
}

// EntryVisitor runs only after a header has passed structural checks.
// The visitor selects a destination for file bytes. A nil writer discards them.
type EntryVisitor func(h *tar.Header) (io.WriteCloser, error)

func VerifyGzipEntries(ctx context.Context, src io.Reader, b Budget, progress Progress, visit EntryVisitor) (Result, error) {
	var zero Result
	if !b.valid() {
		return zero, ErrBudget
	}
	br := bufio.NewReader(reader{ctx, src})
	gz, e := gzip.NewReader(br)
	if e != nil {
		return zero, e
	}
	defer gz.Close()
	gz.Multistream(false)
	result, e := VerifyTarEntries(ctx, gz, b, progress, visit)
	if e != nil {
		return zero, e
	}
	if _, e = br.ReadByte(); e != io.EOF {
		return zero, ErrInvalid
	}
	return result, nil
}

// VerifyTar validates every entry and consumes the complete decompressed stream.
func VerifyTar(ctx context.Context, src io.Reader, b Budget, progress Progress) (Result, error) {
	return VerifyTarEntries(ctx, src, b, progress, nil)
}

func VerifyTarEntries(ctx context.Context, src io.Reader, b Budget, progress Progress, visit EntryVisitor) (Result, error) {
	var zero Result
	if !b.valid() {
		return zero, ErrBudget
	}
	// Bound decompressed framing overhead as well as payload. Budget values cannot overflow.
	max := b.Bytes + b.Metadata*4 + int64(b.Entries)*4096 + 1<<20
	if max < b.Bytes {
		return zero, ErrBudget
	}
	lr := &io.LimitedReader{R: reader{ctx, src}, N: max}
	tr := tar.NewReader(lr)
	h, e := tr.Next()
	if e != nil {
		return zero, e
	}
	raw, e := readRecord(tr, h, marker, 128)
	if e != nil || string(raw) != consistency {
		return zero, ErrInvalid
	}
	r := Result{Consistency: consistency}
	seen := map[string]node{}
	var used int64
	for {
		if e = ctx.Err(); e != nil {
			return zero, e
		}
		h, e = tr.Next()
		if e != nil {
			return zero, ErrInvalid
		}
		if h.Name == footer {
			raw, e = readRecord(tr, h, footer, 4096)
			if e != nil {
				return zero, e
			}
			expected, _ := json.Marshal(r)
			if string(raw) != string(expected) || r.Entries == 0 {
				return zero, ErrInvalid
			}
			break
		}
		if e = charge(b, r, &used, h); e != nil {
			return zero, e
		}
		if h.Name == nativeName {
			if r.Native || r.Entries == 0 || h.Size == 0 || h.Size > 1<<20 || h.Typeflag != tar.TypeReg || h.Mode != 0600 || h.Uid != 0 || h.Gid != 0 || len(h.PAXRecords) != 0 || h.Linkname != "" {
				return zero, ErrInvalid
			}
			r.Native = true
		} else {
			if r.Native || !goodName(h.Name) {
				return zero, ErrInvalid
			}
			if _, ok := seen[h.Name]; ok {
				return zero, ErrInvalid
			}
			if r.Entries == 0 {
				if h.Name != "opt" || h.Typeflag != tar.TypeDir {
					return zero, ErrInvalid
				}
			} else {
				p, ok := seen[path.Dir(h.Name)]
				if !ok || p.kind != tar.TypeDir {
					return zero, ErrInvalid
				}
			}
			nx, omit, e := validHeader(h)
			if e != nil {
				return zero, e
			}
			r.Xattrs += nx
			kind := h.Typeflag
			if omit != "" {
				if h.Name == "opt" {
					return zero, ErrInvalid
				}
				kind = 0
				r.Omitted++
			}
			attrs := map[string]string{}
			for k, v := range h.PAXRecords {
				if strings.HasPrefix(k, "RF.x.") {
					attrs[k] = v
				}
			}
			a, _ := json.Marshal(attrs)
			m := node{kind, h.Mode, h.Uid, h.Gid, h.ModTime.UnixNano(), string(a)}
			if kind == tar.TypeLink {
				old, ok := seen[h.Linkname]
				if !ok || old.kind != tar.TypeReg || old.mode != m.mode || old.uid != m.uid || old.gid != m.gid || old.mtime != m.mtime || old.attrs != m.attrs {
					return zero, ErrInvalid
				}
				r.Hardlinks++
			}
			if kind == tar.TypeSymlink {
				r.Symlinks++
			}
			seen[h.Name] = m
		}
		var dst io.WriteCloser
		var output io.Writer = io.Discard
		if visit != nil && h.Name != nativeName {
			dst, e = visit(h)
			if e != nil {
				return zero, e
			}
			if dst != nil {
				output = dst
			}
		}
		n, e := io.Copy(&fileProgress{w: output, base: r.Bytes, entries: r.Entries, progress: progress}, reader{ctx, tr})
		if dst != nil {
			if closeErr := dst.Close(); e == nil {
				e = closeErr
			}
			if e != nil {
				return zero, e
			}
		}
		if e != nil {
			if ctx.Err() != nil {
				return zero, ctx.Err()
			}
			return zero, ErrInvalid
		}
		if n != h.Size {
			return zero, ErrInvalid
		}
		r.Entries++
		r.Bytes += n
		if progress != nil {
			progress(r.Entries, r.Bytes)
		}
	}
	if _, e = tr.Next(); e != io.EOF {
		return zero, ErrInvalid
	}
	var x [1]byte
	if n, e := lr.Read(x[:]); n != 0 || e != io.EOF || lr.N == 0 {
		return zero, ErrInvalid
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	return r, nil
}

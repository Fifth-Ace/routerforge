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
func (c *capture) visit(f, parent *os.File, name, leaf string) error {
	if e := c.ctx.Err(); e != nil {
		return e
	}
	if !goodName(name) {
		return ErrInvalid
	}
	if c.exclude[name] {
		return c.omission(name, "explicit")
	}
	id, e := mount(f)
	if e != nil {
		return e
	}
	if id != c.mnt {
		return c.omission(name, "nested-mount")
	}
	st, v, e := stat(f)
	if e != nil {
		return e
	}
	if st.Mode()&os.ModeSocket != 0 {
		return c.omission(name, "socket")
	}
	if uint64(v.Uid) > 1<<31-1 || uint64(v.Gid) > 1<<31-1 {
		return ErrInvalid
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
			return ErrInvalid
		}
		p = filepath.Join(fdPath(parent), leaf)
	}
	h.PAXRecords, e = xattrs(p, link)
	if e != nil {
		return fmt.Errorf("metadata %s: %w", name, e)
	}
	c.r.Xattrs += len(h.PAXRecords)
	switch {
	case link:
		if v.Nlink != 1 {
			return ErrInvalid
		}
		h.Typeflag = tar.TypeSymlink
		h.Linkname, e = os.Readlink(p)
		if e != nil || !goodTarget(h.Linkname) {
			return ErrInvalid
		}
		c.r.Symlinks++
		if e = c.header(h); e != nil {
			return e
		}
	case st.IsDir():
		h.Typeflag = tar.TypeDir
		if e = c.header(h); e != nil {
			return e
		}
		d, e := os.Open(fdPath(f))
		if e != nil {
			return e
		}
		defer d.Close()
		s, e := d.Stat()
		if e != nil || !unchanged(st, s) {
			return ErrInvalid
		}
		for {
			names, er := d.Readdirnames(128)
			for _, n := range names {
				if n == "." || n == ".." || strings.Contains(n, "/") {
					return ErrInvalid
				}
				next, e := openAt(f, n)
				if e != nil {
					return e
				}
				e = c.visit(next, f, name+"/"+n, n)
				next.Close()
				if e != nil {
					return e
				}
			}
			if er == io.EOF {
				break
			}
			if er != nil {
				return er
			}
		}
	case st.Mode().IsRegular():
		h.Typeflag = tar.TypeReg
		h.Size = st.Size()
		if v.Nlink > 1 {
			k := inode{uint64(v.Dev), uint64(v.Ino)}
			if old := c.links[k]; old != nil {
				if !unchanged(old.info, st) {
					return ErrInvalid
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
			return e
		}
		if h.Typeflag == tar.TypeReg {
			d, e := os.Open(fdPath(f))
			if e != nil {
				return e
			}
			defer d.Close()
			s, e := d.Stat()
			if e != nil || !unchanged(st, s) {
				return ErrInvalid
			}
			n, e := io.CopyN(&fileProgress{w: c.tw, base: c.r.Bytes, entries: c.r.Entries, progress: c.opt.Progress}, reader{c.ctx, d}, h.Size)
			if e != nil {
				if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
					return ErrInvalid
				}
				return e
			}
			if n != h.Size {
				return ErrInvalid
			}
			var b [1]byte
			if k, e := d.Read(b[:]); k != 0 || e != io.EOF {
				return ErrInvalid
			}
			c.r.Bytes += n
		}
	case st.Mode()&os.ModeNamedPipe != 0:
		h.Typeflag = tar.TypeFifo
		if e = c.header(h); e != nil {
			return e
		}
	default:
		return fmt.Errorf("unsupported special file %s: %w", name, ErrInvalid)
	}
	s, e := f.Stat()
	if e != nil || !unchanged(st, s) {
		return ErrInvalid
	}
	if parent != nil {
		next, e := openAt(parent, leaf)
		if e != nil {
			return e
		}
		s, e = next.Stat()
		next.Close()
		if e != nil || !unchanged(st, s) {
			return ErrInvalid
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
	gz, e := gzip.NewWriterLevel(dst, gzip.BestSpeed)
	if e != nil {
		return zero, e
	}
	tw := tar.NewWriter(gz)
	if e = record(tw, marker, []byte(consistency)); e != nil {
		return zero, e
	}
	c := capture{ctx: ctx, tw: tw, opt: opt, mnt: m, links: map[inode]*linkInfo{}, exclude: ex, r: Result{Consistency: consistency}}
	if e = c.visit(root, nil, "opt", ""); e != nil {
		return zero, e
	}
	for _, l := range c.links {
		if l.count != l.total {
			return zero, fmt.Errorf("hardlink crosses capture scope: %w", ErrInvalid)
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
	if e = gz.Close(); e != nil {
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
		if omission != "explicit" && omission != "nested-mount" && omission != "socket" {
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

// Verify parses the complete stream, including gzip checksum and physical EOF.
// A caller must also authenticate its encryption envelope to EOF.
func Verify(ctx context.Context, src io.Reader, b Budget, progress Progress) (Result, error) {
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
	// Bound decompressed framing overhead as well as payload. Budget values cannot overflow.
	max := b.Bytes + b.Metadata*4 + int64(b.Entries)*4096 + 1<<20
	if max < b.Bytes {
		return zero, ErrBudget
	}
	lr := &io.LimitedReader{R: reader{ctx, gz}, N: max}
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
		n, e := io.Copy(&fileProgress{w: io.Discard, base: r.Bytes, entries: r.Entries, progress: progress}, reader{ctx, tr})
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
	if _, e = br.ReadByte(); e != io.EOF {
		return zero, ErrInvalid
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	return r, nil
}

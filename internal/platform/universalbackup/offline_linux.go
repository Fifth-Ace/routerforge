//go:build linux

package universalbackup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

// Offline archives have a distinct type marker and suffix; the ordinary RFUB
// importer must never treat privileged filesystem metadata as live restore data.
const offlineMarker = "RF-ENTWARE-OFFLINE-v1"
const offlineMarkerData = "RouterForge offline Entware tree v1\n"

var ErrOffline = errors.New("OFFLINE_MIGRATION_UNSAFE_OR_UNSUPPORTED")

type OfflineResult struct {
	EmptyLostFound bool   `json:"empty_lost_found,omitempty"`
	Path           string `json:"path,omitempty"`
	SHA256         string `json:"sha256"`
	Entries        int    `json:"entries"`
	Bytes          int64  `json:"bytes"`
	Symlinks       int    `json:"symlinks"`
	Hardlinks      int    `json:"hardlinks"`
}

type offlineMount struct{ id, device, root, point, flags, fs, super string }

func offlineMounts() ([]offlineMount, error) {
	f, e := os.Open("/proc/self/mountinfo")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return nil, ErrOffline
	}
	out := []offlineMount{}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		a := strings.Fields(line)
		if len(a) < 10 {
			return nil, ErrOffline
		}
		i := 6
		for i < len(a) && a[i] != "-" {
			i++
		}
		if i+3 >= len(a) {
			return nil, ErrOffline
		}
		out = append(out, offlineMount{a[0], a[2], unescape.Replace(a[3]), unescape.Replace(a[4]), a[5], a[i+1], a[i+3]})
	}
	return out, nil
}
func hasMountFlag(flags, want string) bool {
	for _, v := range strings.Split(flags, ",") {
		if v == want {
			return true
		}
	}
	return false
}
func checkOfflineMount(rows []offlineMount, id, p string, readOnly bool) error {
	var found *offlineMount
	for i := range rows {
		m := &rows[i]
		if m.id == id {
			if found != nil {
				return ErrOffline
			}
			found = m
		}
	}
	if found == nil || found.point != p || found.root != "/" || found.fs != "ext4" || p == "/" || within("/opt", p) || within("/proc", p) || within("/sys", p) || within("/dev", p) {
		return ErrOffline
	}
	flag := "rw"
	if readOnly {
		flag = "ro"
	}
	if !hasMountFlag(found.flags, flag) || !hasMountFlag(found.super, flag) {
		return ErrOffline
	}
	// Reject aliases and bind mounts of this filesystem, including active /opt.
	// Reject nested mounts even if a different device, rather than silently omit.
	for _, m := range rows {
		if m.id != id && (m.device == found.device || within(p, m.point)) {
			return ErrOffline
		}
	}
	return nil
}
func statDev(f *os.File) (uint64, error) {
	s, e := f.Stat()
	if e != nil {
		return 0, e
	}
	v, ok := s.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, ErrOffline
	}
	return uint64(v.Dev), nil
}
func openOfflineVolume(p string, readOnly bool) (*os.File, error) {
	if os.Geteuid() != 0 || p == "" || !filepath.IsAbs(p) || p != filepath.Clean(p) || len(p) > 512 || strings.ContainsAny(p, "\x00\r\n\t\\") {
		return nil, ErrOffline
	}
	f, e := openRoot(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	id, e := mountID(f)
	if e != nil {
		return nil, e
	}
	rows, e := offlineMounts()
	if e != nil {
		return nil, e
	}
	if e = checkOfflineMount(rows, id, p, readOnly); e != nil {
		return nil, e
	}
	dev, e := statDev(f)
	if e != nil {
		return nil, e
	}
	for _, active := range []string{"/", "/opt"} {
		x, e := os.Stat(active)
		if os.IsNotExist(e) && active == "/opt" {
			continue
		}
		if e != nil {
			return nil, e
		}
		st, ok := x.Sys().(*syscall.Stat_t)
		if !ok || uint64(st.Dev) == dev {
			return nil, ErrOffline
		}
	}
	st, e := f.Stat()
	if e != nil {
		return nil, e
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || raw.Uid != 0 || st.Mode().Perm()&0022 != 0 {
		return nil, ErrOffline
	}
	if !readOnly {
		if e = offlineNoXattr(fdPath(f), false); e != nil {
			return nil, e
		}
	}
	return os.Open(fdPath(f))
}
func offlineNoXattr(p string, symlink bool) error {
	var n int
	var e error
	if symlink {
		v, err := syscall.BytePtrFromString(p)
		if err != nil {
			return ErrOffline
		}
		r, _, errno := syscall.Syscall(syscall.SYS_LLISTXATTR, uintptr(unsafe.Pointer(v)), 0, 0)
		if errno != 0 {
			e = errno
		} else {
			n = int(r)
		}
	} else {
		n, e = syscall.Listxattr(p, nil)
	}
	if e != nil || n != 0 {
		return ErrOffline
	}
	return nil
}
func offlineLinkOK(name, target string) bool {
	if target == "" || !utf8.ValidString(target) || len(target) > 512 || strings.ContainsAny(target, "\\\x00\r\n") {
		return false
	}
	if strings.HasPrefix(target, "/") {
		return within("/opt", path.Clean(target))
	}
	return within("opt", path.Clean(path.Join(path.Dir(name), target)))
}
func offlineName(name string) bool {
	return permittedName(name) && within("opt", name) && strings.Count(name, "/") <= 128
}

type offlineInode struct{ dev, ino uint64 }
type offlineLink struct {
	name         string
	count, total uint64
}
type offlineCapture struct {
	ctx      context.Context
	tw       *tar.Writer
	mount    string
	result   OfflineResult
	links    map[offlineInode]*offlineLink
	progress Progress
}

func (w *offlineCapture) visit(f *os.File, name, symlinkPath string) (err error) {
	defer func() {
		if err != nil {
			if _, located := err.(*offlinePathError); !located {
				err = &offlinePathError{name, err}
			}
		}
	}()
	if e := w.ctx.Err(); e != nil {
		return e
	}
	if !offlineName(name) || w.result.Entries >= MaxEntries {
		return ErrLimit
	}
	id, e := mountID(f)
	if e != nil || id != w.mount {
		return ErrOffline
	}
	st, e := f.Stat()
	if e != nil {
		return e
	}
	v, ok := st.Sys().(*syscall.Stat_t)
	if !ok || uint64(v.Uid) > 1<<31-1 || uint64(v.Gid) > 1<<31-1 || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || (!st.IsDir() && st.Mode()&os.ModeSticky != 0) {
		return ErrOffline
	}
	symlink := st.Mode()&os.ModeSymlink != 0
	checkPath := fdPath(f)
	if symlink {
		checkPath = symlinkPath
	}
	if e = offlineNoXattr(checkPath, symlink); e != nil {
		return fmt.Errorf("extended metadata: %w", e)
	}
	h := &tar.Header{Name: name, Mode: int64(st.Mode().Perm()), Uid: int(v.Uid), Gid: int(v.Gid), ModTime: st.ModTime(), Format: tar.FormatPAX}
	if st.IsDir() && st.Mode()&os.ModeSticky != 0 {
		h.Mode |= 01000
	}
	w.result.Entries++
	switch {
	case symlink:
		if v.Nlink != 1 || symlinkPath == "" {
			return ErrOffline
		}
		target, e := os.Readlink(symlinkPath)
		if e != nil || !offlineLinkOK(name, target) {
			return fmt.Errorf("unsupported link: %w", ErrOffline)
		}
		after, e := os.Lstat(symlinkPath)
		if e != nil || !same(st, after) {
			return ErrSource
		}
		h.Typeflag = tar.TypeSymlink
		h.Linkname = target
		h.Mode = 0777
		w.result.Symlinks++
		if e = w.header(h); e != nil {
			return e
		}
	case st.IsDir():
		h.Typeflag = tar.TypeDir
		if e = w.header(h); e != nil {
			return e
		}
		d, e := os.Open(fdPath(f))
		if e != nil {
			return e
		}
		defer d.Close()
		actual, e := d.Stat()
		if e != nil || !same(st, actual) {
			return ErrSource
		}
		for {
			children, err := d.Readdirnames(128)
			for _, child := range children {
				if !permittedName(child) || strings.Contains(child, "/") {
					return &offlinePathError{name + "/" + child, ErrOffline}
				}
				next, e := openAt(f, child)
				if e != nil {
					return &offlinePathError{name + "/" + child, e}
				}
				if name == "opt" && child == "lost+found" {
					e = checkOfflineLostFound(next, w.mount)
					next.Close()
					if e != nil {
						return &offlinePathError{"opt/lost+found", e}
					}
					w.result.EmptyLostFound = true
					continue
				}
				if name == "opt" && (strings.HasPrefix(child, "rf-offline-") || strings.HasPrefix(child, ".rf-offline-")) {
					next.Close()
					return &offlinePathError{path.Join(name, child), ErrOffline}
				}
				e = w.visit(next, path.Join(name, child), filepath.Join(fdPath(f), child))
				next.Close()
				if e != nil {
					return e
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
		}
	case st.Mode().IsRegular():
		if v.Nlink > 1 {
			k := offlineInode{uint64(v.Dev), uint64(v.Ino)}
			if previous := w.links[k]; previous != nil {
				previous.count++
				h.Typeflag = tar.TypeLink
				h.Linkname = previous.name
				w.result.Hardlinks++
				return w.header(h)
			}
			w.links[k] = &offlineLink{name, 1, uint64(v.Nlink)}
		}
		if st.Size() < 0 || st.Size() > MaxBytes-w.result.Bytes {
			return ErrLimit
		}
		h.Typeflag = tar.TypeReg
		h.Size = st.Size()
		if e = w.header(h); e != nil {
			return e
		}
		if w.tw == nil {
			w.result.Bytes += st.Size()
			break
		}
		d, e := os.Open(fdPath(f))
		if e != nil {
			return e
		}
		defer d.Close()
		actual, e := d.Stat()
		if e != nil || !same(st, actual) {
			return ErrSource
		}
		n, e := io.CopyN(&progressWriter{w: w.tw, base: w.result.Bytes, entries: w.result.Entries, progress: w.progress}, contextReader{w.ctx, d}, st.Size())
		if e != nil || n != st.Size() {
			return ErrSource
		}
		w.result.Bytes += n
		var extra [1]byte
		if k, err := d.Read(extra[:]); k != 0 || err != io.EOF {
			return ErrSource
		}
	default:
		return fmt.Errorf("special file: %w", ErrOffline)
	}
	after, e := f.Stat()
	if e != nil || !same(st, after) {
		return ErrSource
	}
	if w.progress != nil {
		w.progress(w.result.Entries, w.result.Bytes)
	}
	return nil
}
func (w *offlineCapture) header(h *tar.Header) error {
	if w.tw == nil {
		return nil
	}
	return w.tw.WriteHeader(h)
}

func (w *offlineCapture) checkLinks() error {
	first := ""
	for _, v := range w.links {
		if v.count != v.total && (first == "" || v.name < first) {
			first = v.name
		}
	}
	if first != "" {
		return &offlinePathError{first, fmt.Errorf("external hardlink group: %w", ErrOffline)}
	}
	return nil
}

func captureOffline(ctx context.Context, src *os.File, dst io.Writer, key string, progress Progress) (OfflineResult, error) {
	var r OfflineResult
	id, e := mountID(src)
	if e != nil {
		return r, e
	}
	enc, e := newEnvelopeWriter(dst, key)
	if e != nil {
		return r, e
	}
	gz, e := gzip.NewWriterLevel(enc, gzip.BestSpeed)
	if e != nil {
		return r, e
	}
	tw := tar.NewWriter(gz)
	if e = tw.WriteHeader(&tar.Header{Name: offlineMarker, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(offlineMarkerData))}); e != nil {
		return r, e
	}
	if _, e = io.WriteString(tw, offlineMarkerData); e != nil {
		return r, e
	}
	w := offlineCapture{ctx: ctx, tw: tw, mount: id, links: map[offlineInode]*offlineLink{}, progress: progress}
	if e = w.visit(src, "opt", ""); e != nil {
		return r, e
	}
	if e = w.checkLinks(); e != nil {
		return r, e
	}
	if e = tw.Close(); e != nil {
		return r, e
	}
	if e = gz.Close(); e != nil {
		return r, e
	}
	if e = enc.Close(); e != nil {
		return r, e
	}
	return w.result, nil
}

type offlineMeta struct {
	kind     byte
	mode     int64
	uid, gid int
	mtime    time.Time
}

func offlineHeader(h *tar.Header) error {
	if !offlineName(h.Name) || h.Mode < 0 || h.Mode > 01777 || (h.Mode > 0777 && h.Typeflag != tar.TypeDir) || h.Uid < 0 || h.Gid < 0 || int64(h.Uid) > 1<<31-1 || int64(h.Gid) > 1<<31-1 || h.Size < 0 || len(h.Linkname) > 512 || len(h.Xattrs) != 0 {
		return ErrOffline
	}
	for k := range h.PAXRecords {
		switch k {
		case "path", "linkpath", "mtime", "atime", "ctime", "size", "uid", "gid":
		default:
			return ErrOffline
		}
	}
	switch h.Typeflag {
	case tar.TypeReg:
		if h.Linkname != "" {
			return ErrOffline
		}
	case tar.TypeDir:
		if h.Size != 0 || h.Linkname != "" {
			return ErrOffline
		}
	case tar.TypeSymlink:
		if h.Size != 0 || h.Mode != 0777 || !offlineLinkOK(h.Name, h.Linkname) {
			return ErrOffline
		}
	case tar.TypeLink:
		if h.Size != 0 || !offlineName(h.Linkname) {
			return ErrOffline
		}
	default:
		return ErrOffline
	}
	return nil
}

// Visitor only receives validated, ordered headers. The final authenticated EOF
// must be verified before an extracted tree is marked ready.
func scanOffline(ctx context.Context, src io.Reader, key string, visit func(*tar.Header, io.Reader) error, progress Progress) (OfflineResult, error) {
	var result OfflineResult
	hash := sha256.New()
	enc, e := newEnvelopeReader(io.TeeReader(src, hash), key)
	if e != nil {
		return result, e
	}
	b := bufio.NewReader(enc)
	gz, e := gzip.NewReader(b)
	if e != nil {
		return result, e
	}
	defer gz.Close()
	gz.Multistream(false)
	bounded := &io.LimitedReader{R: contextReader{ctx, gz}, N: MaxBytes + (64 << 20) + 1}
	tr := tar.NewReader(bounded)
	first, e := tr.Next()
	if e != nil || first.Name != offlineMarker || first.Typeflag != tar.TypeReg || first.Size != int64(len(offlineMarkerData)) {
		return result, ErrOffline
	}
	raw, e := io.ReadAll(tr)
	if e != nil || string(raw) != offlineMarkerData {
		return result, ErrOffline
	}
	seen := map[string]offlineMeta{}
	for {
		if e = ctx.Err(); e != nil {
			return result, e
		}
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return result, e
		}
		if result.Entries >= MaxEntries {
			return result, ErrLimit
		}
		if e = offlineHeader(h); e != nil {
			return result, e
		}
		if _, ok := seen[h.Name]; ok {
			return result, ErrOffline
		}
		if result.Entries == 0 {
			if h.Name != "opt" || h.Typeflag != tar.TypeDir {
				return result, ErrOffline
			}
		} else if parent, ok := seen[path.Dir(h.Name)]; !ok || parent.kind != tar.TypeDir {
			return result, ErrOffline
		}
		meta := offlineMeta{h.Typeflag, h.Mode, h.Uid, h.Gid, h.ModTime}
		if h.Typeflag == tar.TypeLink {
			old, ok := seen[h.Linkname]
			if !ok || old.kind != tar.TypeReg || old.mode != meta.mode || old.uid != meta.uid || old.gid != meta.gid || !old.mtime.Equal(meta.mtime) {
				return result, ErrOffline
			}
			result.Hardlinks++
		}
		if h.Typeflag == tar.TypeSymlink {
			result.Symlinks++
		}
		if h.Size > MaxBytes-result.Bytes {
			return result, ErrLimit
		}
		lr := &io.LimitedReader{R: tr, N: h.Size}
		if visit != nil {
			if e = visit(h, lr); e != nil {
				return result, e
			}
		}
		if _, e = io.Copy(io.Discard, lr); e != nil || lr.N != 0 {
			return result, ErrSource
		}
		result.Bytes += h.Size
		result.Entries++
		seen[h.Name] = meta
		if progress != nil {
			progress(result.Entries, result.Bytes)
		}
	}
	var extra [1]byte
	if n, e := bounded.Read(extra[:]); n != 0 || e != io.EOF || bounded.N == 0 {
		return result, ErrSource
	}
	if _, e = b.ReadByte(); e != io.EOF {
		return result, ErrEncryption
	}
	if result.Entries == 0 {
		return result, ErrOffline
	}
	result.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return result, nil
}

// Output is inside a fresh root-only wrapper on the detached volume. Directory
// metadata is applied last; links are never followed when extracting children.
type offlineDir struct {
	path string
	meta offlineMeta
}

func setOfflineMetadata(f *os.File, h offlineMeta) error {
	if e := f.Chown(h.uid, h.gid); e != nil {
		return e
	}
	mode := os.FileMode(h.mode & 0777)
	if h.mode&01000 != 0 {
		mode |= os.ModeSticky
	}
	if e := f.Chmod(mode); e != nil {
		return e
	}
	if e := os.Chtimes(fdPath(f), h.mtime, h.mtime); e != nil {
		return e
	}
	if e := offlineNoXattr(fdPath(f), false); e != nil {
		return e
	}
	return f.Sync()
}
func extractOffline(ctx context.Context, archive io.Reader, key, stage string, progress Progress) (OfflineResult, error) {
	dirs := []offlineDir{}
	r, e := scanOffline(ctx, archive, key, func(h *tar.Header, src io.Reader) error {
		dst := filepath.Join(stage, h.Name)
		meta := offlineMeta{h.Typeflag, h.Mode, h.Uid, h.Gid, h.ModTime}
		switch h.Typeflag {
		case tar.TypeDir:
			if e := os.Mkdir(dst, 0700); e != nil {
				return e
			}
			dirs = append(dirs, offlineDir{dst, meta})
		case tar.TypeSymlink:
			if e := os.Symlink(h.Linkname, dst); e != nil {
				return e
			}
			if e := os.Lchown(dst, h.Uid, h.Gid); e != nil {
				return e
			}
			return offlineNoXattr(dst, true)
		case tar.TypeLink:
			if e := os.Link(filepath.Join(stage, h.Linkname), dst); e != nil {
				return e
			}
			f, e := os.Open(dst)
			if e != nil {
				return e
			}
			defer f.Close()
			return f.Sync()
		case tar.TypeReg:
			var fs syscall.Statfs_t
			if e := syscall.Statfs(stage, &fs); e != nil {
				return e
			}
			if fs.Ffree < 2 || fs.Bsize <= 0 || uint64(fs.Bavail) < uint64(fullReserve+h.Size+int64(fs.Bsize)-1)/uint64(fs.Bsize) {
				return ErrFullSpace
			}
			f, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
			defer f.Close()
			if n, e := io.Copy(f, contextReader{ctx, src}); e != nil || n != h.Size {
				return ErrSource
			}
			return setOfflineMetadata(f, meta)
		}
		return nil
	}, progress)
	if e != nil {
		return r, e
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if e = ctx.Err(); e != nil {
			return r, e
		}
		f, e := os.Open(dirs[i].path)
		if e != nil {
			return r, e
		}
		e = setOfflineMetadata(f, dirs[i].meta)
		f.Close()
		if e != nil {
			return r, e
		}
	}
	return r, nil
}

func offlineArchiveOpen(p string) (*os.File, error) {
	if !filepath.IsAbs(p) || p != filepath.Clean(p) || len(p) > 512 || !strings.HasSuffix(p, ".rfom") {
		return nil, ErrOffline
	}
	parent, e := openRoot(filepath.Dir(p))
	if e != nil {
		return nil, e
	}
	defer parent.Close()
	f, e := openAt(parent, filepath.Base(p))
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > MaxArchiveBytes {
		return nil, ErrOffline
	}
	return os.Open(fdPath(f))
}

// OfflineCapture never writes to the source volume. Both volumes must be
// independent, already mounted ext4 filesystems, the source read-only.
func OfflineCapture(ctx context.Context, source, volume, key string, progress Progress) (OfflineResult, error) {
	var r OfflineResult
	if !ValidKey(key) {
		return r, ErrEncryption
	}
	src, e := openOfflineVolume(source, true)
	if e != nil {
		return r, e
	}
	defer src.Close()
	inventory, e := (Store{Root: source}).migrationTarget(ctx)
	if e != nil || inventory.pending != 0 || len(inventory.packages) == 0 {
		return r, fmt.Errorf("%w: Entware package inventory unavailable or pending", ErrOffline)
	}
	dst, e := openOfflineVolume(volume, false)
	if e != nil {
		return r, e
	}
	defer dst.Close()
	targetMount, e := mountID(dst)
	if e != nil {
		return r, e
	}
	if _, e = targetOfflineLostFound(dst, targetMount); e != nil {
		return r, e
	}
	a, e := statDev(src)
	if e != nil {
		return r, e
	}
	b, e := statDev(dst)
	if e != nil || a == b {
		return r, ErrOffline
	}
	name, e := randomName("rf-offline-", ".rfom")
	if e != nil {
		return r, e
	}
	temp, e := os.CreateTemp(fdPath(dst), ".rf-offline-part-")
	if e != nil {
		return r, e
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	r, e = captureOffline(ctx, src, &fullSpaceWriter{f: temp, d: dst}, key, progress)
	if e != nil {
		return r, e
	}
	if e = temp.Sync(); e != nil {
		return r, e
	}
	if _, e = temp.Seek(0, 0); e != nil {
		return r, e
	}
	verified, e := scanOffline(ctx, temp, key, nil, nil)
	if e != nil || r.Entries != verified.Entries || r.Bytes != verified.Bytes || r.Symlinks != verified.Symlinks || r.Hardlinks != verified.Hardlinks {
		return r, ErrSource
	}
	if e = ctx.Err(); e != nil {
		return r, e
	}
	if e = os.Link(temp.Name(), filepath.Join(fdPath(dst), name)); e != nil {
		return r, e
	}
	if e = os.Remove(temp.Name()); e != nil {
		return r, ErrPublishUncertain
	}
	if e = dst.Sync(); e != nil {
		return r, ErrPublishUncertain
	}
	verified.Path = filepath.Join(volume, name)
	verified.EmptyLostFound = r.EmptyLostFound
	return verified, nil
}
func OfflineVerify(ctx context.Context, archive, key string, progress Progress) (OfflineResult, error) {
	f, e := offlineArchiveOpen(archive)
	if e != nil {
		return OfflineResult{}, e
	}
	defer f.Close()
	return scanOffline(ctx, f, key, nil, progress)
}

// OfflineRestore returns a private, detached tree with a READY receipt only
// after complete authentication and durability checks. It never mounts or
// activates Entware, and never overwrites an existing destination tree.
func OfflineRestore(ctx context.Context, archive, volume, key, expected string, progress Progress) (OfflineResult, error) {
	var r OfflineResult
	if !validDigest(expected) || !ValidKey(key) {
		return r, ErrOffline
	}
	f, e := offlineArchiveOpen(archive)
	if e != nil {
		return r, e
	}
	defer f.Close()
	dst, e := openOfflineVolume(volume, false)
	if e != nil {
		return r, e
	}
	defer dst.Close()
	targetMount, e := mountID(dst)
	if e != nil {
		return r, e
	}
	if _, e = targetOfflineLostFound(dst, targetMount); e != nil {
		return r, e
	}
	return restoreOfflineToVolume(ctx, f, dst, volume, key, expected, progress)
}

func restoreOfflineToVolume(ctx context.Context, f io.Reader, dst *os.File, volume, key, expected string, progress Progress) (OfflineResult, error) {
	var r OfflineResult
	if !ValidKey(key) || !validDigest(expected) {
		return r, ErrOffline
	}
	name, e := randomName("rf-offline-recovery-", "")
	if e != nil {
		return r, e
	}
	stage := filepath.Join(fdPath(dst), name)
	if e = os.Mkdir(stage, 0700); e != nil {
		return r, e
	}
	ready := false
	defer func() {
		if !ready {
			_ = os.RemoveAll(stage)
		}
	}()
	r, e = extractOffline(ctx, f, key, stage, progress)
	if e != nil {
		return r, e
	}
	if r.SHA256 != expected {
		return r, ErrRestorePlan
	}
	if e = ctx.Err(); e != nil {
		return r, e
	}
	d, e := os.Open(stage)
	if e != nil {
		return r, e
	}
	defer d.Close()
	if e = d.Sync(); e != nil {
		return r, e
	}
	if e = dst.Sync(); e != nil {
		return r, e
	}
	receipt, e := os.OpenFile(filepath.Join(stage, "READY"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return r, e
	}
	_, e = io.WriteString(receipt, r.SHA256+"\n")
	if e == nil {
		e = receipt.Sync()
	}
	ce := receipt.Close()
	if e != nil {
		return r, e
	}
	if ce != nil {
		return r, ce
	}
	if e = d.Sync(); e != nil {
		return r, e
	}
	ready = true
	r.Path = filepath.Join(volume, name, "opt")
	return r, nil
}

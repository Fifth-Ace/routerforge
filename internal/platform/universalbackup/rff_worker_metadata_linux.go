//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func workerAttributes(h *tar.Header) (map[string][]byte, error) {
	attrs := make(map[string][]byte)
	for k, v := range h.PAXRecords {
		if !strings.HasPrefix(k, "RF.x.") {
			continue
		}
		name, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(k, "RF.x."))
		if err != nil || !strings.HasPrefix(string(name), "user.") {
			return nil, fmt.Errorf("unsupported extended attribute: %w", ErrOffline)
		}
		val, err := base64.RawStdEncoding.Strict().DecodeString(v)
		if err != nil {
			return nil, ErrOffline
		}
		attrs[string(name)] = val
	}
	return attrs, nil
}

type workerEntryPolicy func(*tar.Header) (bool, error)

func workerEntry(h *tar.Header) (bool, error) {
	return workerEntryWithPrivileges(h, false)
}

func workerEntryWithPrivileges(h *tar.Header, replacement bool) (bool, error) {
	if why := h.PAXRecords["RF.omit"]; why != "" {
		if why == "explicit" && strings.HasPrefix(h.Name, "opt/") {
			return false, nil
		}
		return false, fmt.Errorf("archive omission %q prevents complete recovery: %w", why, ErrOffline)
	}
	if h.Name != "opt" && (!strings.HasPrefix(h.Name, "opt/") || len(h.Name) > 4096) {
		return false, ErrOffline
	}
	if h.Typeflag == tar.TypeSymlink && !offlineLinkOK(h.Name, h.Linkname) {
		return false, fmt.Errorf("unsafe symbolic link: %w", ErrOffline)
	}
	if !time.Unix(0, h.ModTime.UnixNano()).Equal(h.ModTime) {
		return false, fmt.Errorf("unsupported timestamp: %w", ErrOffline)
	}
	if h.Mode&06000 != 0 {
		// Only replacement of a trusted offline system permits these bits.
		// The caller of InstallRFFVolume requires a nosuid,nodev,noexec mount.
		valid := h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeLink ||
			(h.Typeflag == tar.TypeDir && h.Mode&04000 == 0)
		if !replacement || !valid {
			return false, fmt.Errorf("unsupported privileged mode: %w", ErrOffline)
		}
	}
	if h.Name == "opt" && (h.Uid != 0 || h.Mode&07022 != 0) {
		return false, ErrOffline
	}
	_, err := workerAttributes(h)
	return true, err
}

func workerParent(wrapper *os.File, name, mount string) (*os.File, string, error) {
	parts := strings.Split(name, "/")
	d, err := os.Open(fdPath(wrapper))
	if err != nil {
		return nil, "", err
	}
	for _, part := range parts[:len(parts)-1] {
		if part == "" || part == "." || part == ".." {
			d.Close()
			return nil, "", ErrOffline
		}
		f, err := openAt(d, part)
		d.Close()
		if err != nil {
			return nil, "", err
		}
		st, err := f.Stat()
		id, idErr := mountID(f)
		if err != nil || idErr != nil || !st.IsDir() || id != mount {
			f.Close()
			return nil, "", ErrOffline
		}
		d, err = os.Open(fdPath(f))
		f.Close()
		if err != nil {
			return nil, "", err
		}
	}
	leaf := parts[len(parts)-1]
	if leaf == "" || leaf == "." || leaf == ".." {
		d.Close()
		return nil, "", ErrOffline
	}
	return d, leaf, nil
}

func workerMetadata(parent *os.File, leaf string, h *tar.Header) error {
	pin, err := openAt(parent, leaf)
	if err != nil {
		return err
	}
	defer pin.Close()
	dirfd := int(parent.Fd())
	if err = unix.Fchownat(dirfd, leaf, h.Uid, h.Gid, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	symlink := h.Typeflag == tar.TypeSymlink
	if !symlink {
		if err = unix.Chmod(fdPath(pin), uint32(h.Mode)); err != nil {
			return err
		}
	}
	attrs, err := workerAttributes(h)
	if err != nil {
		return err
	}
	for name, v := range attrs {
		if symlink {
			err = unix.Lsetxattr(filepath.Join(fdPath(parent), leaf), name, v, 0)
		} else {
			err = unix.Setxattr(fdPath(pin), name, v, 0)
		}
		if err != nil {
			return err
		}
	}
	ts := unix.NsecToTimespec(h.ModTime.UnixNano())
	if err = unix.UtimesNanoAt(dirfd, leaf, []unix.Timespec{{Nsec: unix.UTIME_OMIT}, ts}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeDir {
		f, err := os.Open(fdPath(pin))
		if err != nil {
			return err
		}
		defer f.Close()
		return f.Sync()
	}
	return parent.Sync()
}

type workerFile struct {
	*os.File
	parent *os.File
	leaf   string
	header tar.Header
	check  func() error
}

func (f *workerFile) Write(p []byte) (int, error) {
	if err := f.check(); err != nil {
		return 0, err
	}
	return f.File.Write(p)
}

func (f *workerFile) Close() error {
	defer f.parent.Close()
	if err := f.File.Close(); err != nil {
		return err
	}
	if err := f.check(); err != nil {
		return err
	}
	return workerMetadata(f.parent, f.leaf, &f.header)
}

func workerExtract(ctx context.Context, wrapper *os.File, mount string, check func() error, visit func(func(*tar.Header) (io.WriteCloser, error)) (FullResult, error), policy workerEntryPolicy) (FullResult, error) {
	var dirs []tar.Header
	result, err := visit(func(h *tar.Header) (out io.WriteCloser, err error) {
		defer func() {
			if err != nil {
				err = &offlinePathError{h.Name, err}
			}
		}()
		keep, err := policy(h)
		if err != nil || !keep {
			return nil, err
		}
		d, leaf, err := workerParent(wrapper, h.Name, mount)
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			defer d.Close()
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err = unix.Mkdirat(int(d.Fd()), leaf, 0700); err != nil {
				return nil, err
			}
			dirs = append(dirs, *h)
		case tar.TypeReg:
			fd, err := unix.Openat(int(d.Fd()), leaf, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
			if err != nil {
				d.Close()
				return nil, err
			}
			return &workerFile{os.NewFile(uintptr(fd), leaf), d, leaf, *h, check}, nil
		case tar.TypeSymlink:
			if err = unix.Symlinkat(h.Linkname, int(d.Fd()), leaf); err != nil {
				return nil, err
			}
			return nil, workerMetadata(d, leaf, h)
		case tar.TypeLink:
			src, name, err := workerParent(wrapper, h.Linkname, mount)
			if err != nil {
				return nil, err
			}
			defer src.Close()
			return nil, unix.Linkat(int(src.Fd()), name, int(d.Fd()), leaf, 0)
		case tar.TypeFifo:
			if err = unix.Mknodat(int(d.Fd()), leaf, unix.S_IFIFO|0600, 0); err != nil {
				return nil, err
			}
			return nil, workerMetadata(d, leaf, h)
		default:
			return nil, ErrOffline
		}
		return nil, nil
	})
	if err != nil {
		return result, err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err = check(); err != nil {
			return result, err
		}
		h := &dirs[i]
		d, leaf, err := workerParent(wrapper, h.Name, mount)
		if err != nil {
			return result, err
		}
		err = workerMetadata(d, leaf, h)
		d.Close()
		if err != nil {
			return result, &offlinePathError{h.Name, err}
		}
	}
	return result, wrapper.Sync()
}

func workerRaw(f *os.File) (*syscall.Stat_t, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, ErrOffline
	}
	return raw, nil
}

func workerReadAttrs(path string, link bool) (map[string][]byte, error) {
	list, get := unix.Listxattr, unix.Getxattr
	if link {
		list, get = unix.Llistxattr, unix.Lgetxattr
	}
	size, err := list(path, nil)
	if err != nil || size > 64<<10 {
		return nil, ErrOffline
	}
	keys := make([]byte, size)
	n, err := list(path, keys)
	if err == nil && n > len(keys) {
		return nil, ErrOffline
	}
	if err != nil {
		return nil, err
	}
	attrs := make(map[string][]byte)
	remaining := 64 << 10
	for _, name := range strings.Split(string(keys[:n]), "\x00") {
		if name == "" {
			continue
		}
		if !strings.HasPrefix(name, "user.") {
			return nil, ErrOffline
		}
		size, err := get(path, name, nil)
		if err != nil || size+len(name) > remaining {
			return nil, ErrOffline
		}
		remaining -= size + len(name)
		value := make([]byte, size)
		n, err := get(path, name, value)
		if err != nil || n != size {
			return nil, ErrOffline
		}
		attrs[name] = value
	}
	return attrs, nil
}

type workerReadback struct {
	hash.Hash
	expected []byte
}

func (w workerReadback) Close() error {
	if !bytes.Equal(w.Sum(nil), w.expected) {
		return ErrSource
	}
	return nil
}

// The permission bits of ordinary Linux symlinks are not used for access
// checks. Mainline Linux creates them with 0777; the native Keenetic target
// has returned 0755 for the same archived link. Accept either observed native
// representation, or the exact archived ordinary mode, only for a real
// symlink. Owner, target, link count, timestamps, attributes and mount identity
// are verified separately. All other entry types retain exact mode checks.
func workerReadbackModeMatches(h *tar.Header, rawMode uint32) bool {
	actual := int64(rawMode & 07777)
	if h.Typeflag != tar.TypeSymlink {
		return actual == h.Mode
	}
	return rawMode&syscall.S_IFMT == syscall.S_IFLNK && h.Mode&^0777 == 0 &&
		(actual == h.Mode || actual == 0777 || actual == 0755)
}

// Check extracted bytes and metadata against the authenticated archive before
// issuing READY. The tree identity and fingerprint protect later transitions.
func workerCheckStaged(ctx context.Context, w *os.File, mount string, scan func(func(*tar.Header) (io.WriteCloser, error)) (FullResult, error), policy workerEntryPolicy) error {
	return workerCheckLocated(ctx, mount, scan, func(name string) (*os.File, string, error) {
		return workerParent(w, name, mount)
	}, -1, false, policy)
}

// The detached installer verifies the union of staged and installed entries.
// Only the staging root's mtime and child count need special treatment during
// directory-entry moves; all descendants use the original read-back checks.
func workerCheckLocated(ctx context.Context, mount string, scan func(func(*tar.Header) (io.WriteCloser, error)) (FullResult, error), locate func(string) (*os.File, string, error), rootChildren int, movingRoot bool, policy workerEntryPolicy) error {
	children, dirs := map[string]int{}, map[string]int{}
	inodes := map[string]uint64{}
	links, wants := map[uint64]uint64{}, map[uint64]uint64{}
	_, err := scan(func(h *tar.Header) (out io.WriteCloser, err error) {
		defer func() {
			if err != nil {
				err = &offlinePathError{h.Name, err}
			}
		}()
		keep, err := policy(h)
		if err != nil || !keep {
			return nil, err
		}
		p, leaf, err := locate(h.Name)
		if err != nil {
			return nil, err
		}
		defer p.Close()
		f, err := openAt(p, leaf)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		raw, err := workerRaw(f)
		if err != nil {
			return nil, err
		}
		id, err := mountID(f)
		if err != nil || id != mount {
			return nil, ErrOffline
		}
		if uint32(h.Uid) != raw.Uid || uint32(h.Gid) != raw.Gid {
			return nil, fmt.Errorf("%w: owner (expected %d:%d, got %d:%d)", ErrRestorePlan, h.Uid, h.Gid, raw.Uid, raw.Gid)
		}
		if !(movingRoot && h.Name == "opt") && raw.Mtim.Nano() != h.ModTime.UnixNano() {
			return nil, fmt.Errorf("%w: mtime (expected %d, got %d)", ErrRestorePlan, h.ModTime.UnixNano(), raw.Mtim.Nano())
		}
		path := fdPath(f)
		link := h.Typeflag == tar.TypeSymlink
		if !workerReadbackModeMatches(h, raw.Mode) {
			return nil, fmt.Errorf("%w: mode (archive %#o, got %#o; type %#o)", ErrRestorePlan, h.Mode, raw.Mode&07777, raw.Mode&syscall.S_IFMT)
		}
		if link {
			path = filepath.Join(fdPath(p), leaf)
		}
		attrs, err := workerReadAttrs(path, link)
		if err != nil {
			return nil, err
		}
		expected, err := workerAttributes(h)
		if err != nil || len(attrs) != len(expected) {
			return nil, fmt.Errorf("%w: xattr count or encoding", ErrRestorePlan)
		}
		for name, val := range expected {
			got, ok := attrs[name]
			if !ok || !bytes.Equal(val, got) {
				return nil, fmt.Errorf("%w: xattr value mismatch", ErrRestorePlan)
			}
		}
		if h.Name != "opt" {
			children[filepath.Dir(h.Name)]++
		}
		ino := uint64(raw.Ino)
		kind := raw.Mode & syscall.S_IFMT
		switch h.Typeflag {
		case tar.TypeDir:
			if kind != syscall.S_IFDIR {
				return nil, fmt.Errorf("%w: directory type", ErrRestorePlan)
			}
			names, err := offlineList(f, MaxEntries*16)
			if err != nil {
				return nil, err
			}
			dirs[h.Name] = len(names)
			if h.Name == "opt" && rootChildren >= 0 {
				dirs[h.Name] = rootChildren
			}
		case tar.TypeSymlink:
			val, err := os.Readlink(path)
			if kind != syscall.S_IFLNK || raw.Nlink != 1 || err != nil || val != h.Linkname {
				return nil, fmt.Errorf("%w: symlink type, link count or target", ErrRestorePlan)
			}
		case tar.TypeFifo:
			if kind != syscall.S_IFIFO || raw.Nlink != 1 {
				return nil, fmt.Errorf("%w: FIFO type or link count", ErrRestorePlan)
			}
		case tar.TypeLink:
			if kind != syscall.S_IFREG || inodes[h.Linkname] != ino {
				return nil, fmt.Errorf("%w: hardlink type or inode", ErrRestorePlan)
			}
			wants[ino]++
		case tar.TypeReg:
			if kind != syscall.S_IFREG || raw.Size != h.Size || wants[ino] != 0 {
				return nil, fmt.Errorf("%w: regular file type, size or inode alias", ErrRestorePlan)
			}
			inodes[h.Name] = ino
			links[ino], wants[ino] = uint64(raw.Nlink), 1
			src, err := os.Open(path)
			if err != nil {
				return nil, err
			}
			defer src.Close()
			disk := sha256.New()
			n, err := io.Copy(disk, contextReader{ctx, io.LimitReader(src, h.Size+1)})
			if err != nil || n != h.Size {
				return nil, ErrSource
			}
			return workerReadback{sha256.New(), disk.Sum(nil)}, nil
		}
		return nil, nil
	})
	if err != nil {
		return err
	}
	for name, n := range dirs {
		if n != children[name] {
			return &offlinePathError{name, ErrRestorePlan}
		}
	}
	for ino, n := range links {
		if wants[ino] != n {
			return ErrRestorePlan
		}
	}
	return nil
}

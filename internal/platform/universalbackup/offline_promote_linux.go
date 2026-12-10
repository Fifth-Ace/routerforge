//go:build linux

package universalbackup

import (
	"archive/tar"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const offlineJournal = "PROMOTION"
const offlineJournalLimit = 16 << 20

var offlineStageName = regexp.MustCompile("^rf-offline-recovery-[0-9a-f]{32}$")

type offlinePromotion struct {
	Version                        int
	Digest, Filesystem             string
	Target, Stage, Tree, LostFound uint64
	Objects                        map[string]offlinePromotionObject
}

type offlinePromotionObject struct {
	Inode         uint64
	Mode          uint32
	UID, GID      uint32
	Size, MtimeNS int64
}

func offlinePromotionStat(raw *syscall.Stat_t) offlinePromotionObject {
	return offlinePromotionObject{uint64(raw.Ino), uint32(raw.Mode), raw.Uid, raw.Gid, raw.Size, raw.Mtim.Nano()}
}

func offlineJournalMAC(key string, data []byte) ([]byte, error) {
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != 32 {
		clear(raw)
		return nil, ErrEncryption
	}
	defer clear(raw)
	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte("RouterForge RFOM promotion journal v2\x00"))
	mac.Write(data)
	return mac.Sum(nil), nil
}

func decodeOfflineJournal(key string, data []byte) (offlinePromotion, error) {
	var plan offlinePromotion
	tag, body, ok := strings.Cut(string(data), "\n")
	if !ok {
		return plan, ErrOffline
	}
	expected, err := hex.DecodeString(tag)
	if err != nil {
		return plan, ErrOffline
	}
	actual, err := offlineJournalMAC(key, []byte(body))
	if err != nil || !hmac.Equal(expected, actual) || json.Unmarshal([]byte(body), &plan) != nil {
		return offlinePromotion{}, fmt.Errorf("promotion journal authentication: %w", ErrOffline)
	}
	return plan, nil
}

func OfflinePromote(ctx context.Context, archive, volume, stage, key, digest string, resume bool, progress Progress) (OfflineResult, error) {
	var zero OfflineResult
	if !offlineStageName.MatchString(stage) || !validDigest(digest) || !ValidKey(key) {
		return zero, ErrOffline
	}
	d, err := openOfflineVolume(volume, false)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	f, err := offlineArchiveOpen(archive)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	name := ""
	if filepath.Dir(archive) == volume {
		name = filepath.Base(archive)
	}
	stable := func() error {
		current, err := openOfflineVolume(volume, false)
		if err != nil {
			return err
		}
		defer current.Close()
		a, err := current.Stat()
		if err != nil {
			return err
		}
		b, err := d.Stat()
		if err != nil || !os.SameFile(a, b) {
			return ErrOffline
		}
		old, err := mountID(d)
		if err != nil {
			return err
		}
		now, err := mountID(current)
		if err != nil || old != now {
			return ErrOffline
		}
		return nil
	}
	result, err := promoteOfflineTree(ctx, d, f, name, stage, key, digest, resume, stable, progress)
	if err == nil {
		result.Path = volume
	}
	return result, err
}

func offlineDirAt(parent *os.File, name, mount string, private bool) (*os.File, error) {
	pin, err := openAt(parent, name)
	if err != nil {
		return nil, err
	}
	defer pin.Close()
	st, err := pin.Stat()
	if err != nil || !st.IsDir() {
		return nil, ErrOffline
	}
	id, err := mountID(pin)
	if err != nil || id != mount {
		return nil, ErrOffline
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || (private && (raw.Uid != 0 || st.Mode() != os.ModeDir|0700)) {
		return nil, ErrOffline
	}
	if err = offlineNoXattr(fdPath(pin), false); err != nil {
		return nil, err
	}
	return os.Open(fdPath(pin))
}

func offlineIno(f *os.File) (uint64, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, ErrOffline
	}
	return uint64(raw.Ino), nil
}

func offlineLocate(parent *os.File, name string) (uint64, error) {
	f, err := openAt(parent, name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return offlineIno(f)
}

func offlineList(d *os.File, limit int) ([]string, error) {
	handle, err := os.Open(fdPath(d))
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	names, err := handle.Readdirnames(limit + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(names) > limit {
		return nil, ErrLimit
	}
	return names, nil
}

func offlineReceipt(d *os.File, name string, max int64) ([]byte, error) {
	f, err := privateFile(d, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, ErrOffline
	}
	return b, nil
}

func writeOfflineJournal(d *os.File, j offlinePromotion, key string) error {
	body, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if len(body)+2*sha256.Size+1 > offlineJournalLimit {
		return ErrLimit
	}
	tag, err := offlineJournalMAC(key, body)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(fdPath(d), ".promotion-part-")
	if err != nil {
		return err
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if _, err = fmt.Fprintf(f, "%x\n%s", tag, body); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), filepath.Join(fdPath(d), offlineJournal)); err != nil {
		return err
	}
	if err = os.Remove(f.Name()); err != nil {
		return ErrPublishUncertain
	}
	return d.Sync()
}

func compareOfflineNode(ctx context.Context, parent *os.File, leaf string, f *os.File, h *tar.Header, data io.Reader, ignoreMtime bool) (*syscall.Stat_t, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || int(raw.Uid) != h.Uid || int(raw.Gid) != h.Gid || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return nil, ErrOffline
	}
	mode := int64(st.Mode().Perm())
	if st.Mode()&os.ModeSticky != 0 {
		mode |= 01000
	}
	symlink := h.Typeflag == tar.TypeSymlink
	if mode != h.Mode || (!symlink && !ignoreMtime && !st.ModTime().Equal(h.ModTime)) {
		return nil, ErrOffline
	}
	p := fdPath(f)
	if symlink {
		p = filepath.Join(fdPath(parent), leaf)
	}
	if err = offlineNoXattr(p, symlink); err != nil {
		return nil, err
	}
	switch h.Typeflag {
	case tar.TypeDir:
		if !st.IsDir() {
			return nil, ErrOffline
		}
	case tar.TypeSymlink:
		target, err := os.Readlink(p)
		if err != nil || st.Mode()&os.ModeSymlink == 0 || raw.Nlink != 1 || target != h.Linkname {
			return nil, ErrOffline
		}
	case tar.TypeLink, tar.TypeReg:
		if !st.Mode().IsRegular() {
			return nil, ErrOffline
		}
		if h.Typeflag == tar.TypeReg {
			if st.Size() != h.Size {
				return nil, ErrOffline
			}
			in, err := os.Open(p)
			if err != nil {
				return nil, err
			}
			defer in.Close()
			a, b := sha256.New(), sha256.New()
			if n, err := io.Copy(a, contextReader{ctx, data}); err != nil || n != h.Size {
				return nil, ErrSource
			}
			if n, err := io.Copy(b, contextReader{ctx, io.LimitReader(in, h.Size+1)}); err != nil || n != h.Size || string(a.Sum(nil)) != string(b.Sum(nil)) {
				return nil, ErrSource
			}
		}
	}
	after, err := f.Stat()
	if err != nil || !same(st, after) {
		return nil, ErrSource
	}
	return raw, nil
}

func verifyOfflinePromotion(ctx context.Context, archive io.Reader, tree, dst *os.File, mount, key string, moved map[string]bool, resume bool, progress Progress) (OfflineResult, map[string]offlinePromotionObject, offlineMeta, error) {
	objects := map[string]offlinePromotionObject{}
	children, dirCounts := map[string]int{}, map[string]int{}
	groups := map[string]uint64{}
	links, wantLinks := map[uint64]uint64{}, map[uint64]uint64{}
	var root offlineMeta
	result, err := scanOffline(ctx, archive, key, func(h *tar.Header, data io.Reader) (err error) {
		defer func() {
			if err != nil {
				err = &offlinePathError{h.Name, err}
			}
		}()
		if h.Name == "opt" {
			root = offlineMeta{h.Typeflag, h.Mode, h.Uid, h.Gid, h.ModTime}
			if h.Uid != 0 || h.Mode&0022 != 0 {
				return ErrOffline
			}
			_, err := compareOfflineNode(ctx, tree, "", tree, h, data, resume)
			return err
		}
		parts := strings.Split(strings.TrimPrefix(h.Name, "opt/"), "/")
		top := parts[0]
		if top == "lost+found" || strings.HasPrefix(top, "rf-offline-") || strings.HasPrefix(top, ".rf-offline-") {
			return ErrOffline
		}
		side := tree
		if moved[top] {
			side = dst
		}
		parent := side
		for _, part := range parts[:len(parts)-1] {
			next, err := offlineDirAt(parent, part, mount, false)
			if parent != side {
				parent.Close()
			}
			if err != nil {
				return err
			}
			parent = next
		}
		if parent != side {
			defer parent.Close()
		}
		leaf := parts[len(parts)-1]
		f, err := openAt(parent, leaf)
		if err != nil {
			return err
		}
		defer f.Close()
		if id, err := mountID(f); err != nil || id != mount {
			return ErrOffline
		}
		raw, err := compareOfflineNode(ctx, parent, leaf, f, h, data, false)
		if err != nil {
			return err
		}
		ino := uint64(raw.Ino)
		if len(parts) == 1 {
			objects[top] = offlinePromotionStat(raw)
		} else {
			children[path.Dir(h.Name)]++
		}
		switch h.Typeflag {
		case tar.TypeDir:
			names, err := offlineList(f, MaxEntries)
			if err != nil {
				return err
			}
			dirCounts[h.Name] = len(names)
		case tar.TypeReg:
			if _, exists := links[ino]; exists {
				return ErrOffline
			}
			groups[h.Name] = ino
			links[ino] = uint64(raw.Nlink)
			wantLinks[ino] = 1
		case tar.TypeLink:
			if groups[h.Linkname] != ino {
				return ErrOffline
			}
			wantLinks[ino]++
		}
		return nil
	}, progress)
	if err != nil {
		return result, nil, root, err
	}
	for name, n := range dirCounts {
		if children[name] != n {
			return result, nil, root, &offlinePathError{name, ErrOffline}
		}
	}
	for name, ino := range groups {
		if links[ino] != wantLinks[ino] {
			return result, nil, root, &offlinePathError{name, ErrOffline}
		}
	}
	return result, objects, root, nil
}

// The journal is durable before the first rename. Recovery derives state from
// exact inode placement and rechecks the combined tree against the archive.
func promoteOfflineTree(ctx context.Context, d *os.File, archive io.Reader, archiveName, stage, key, digest string, resume bool, stable func() error, progress Progress) (OfflineResult, error) {
	var zero OfflineResult
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return zero, err
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	mount, err := mountID(d)
	if err != nil {
		return zero, err
	}
	wrapper, err := offlineDirAt(d, stage, mount, true)
	if err != nil {
		return zero, err
	}
	defer wrapper.Close()
	tree, err := offlineDirAt(wrapper, "opt", mount, false)
	if err != nil {
		return zero, err
	}
	defer tree.Close()
	ready, err := offlineReceipt(wrapper, "READY", 65)
	if err != nil || string(ready) != digest+"\n" {
		return zero, fmt.Errorf("READY digest: %w", ErrRestorePlan)
	}
	var fs syscall.Statfs_t
	if err = syscall.Fstatfs(int(d.Fd()), &fs); err != nil {
		return zero, err
	}
	lostFound, err := targetOfflineLostFound(d, mount)
	if err != nil {
		return zero, err
	}
	j := offlinePromotion{Version: 2, Digest: digest, Filesystem: fmt.Sprint(fs.Fsid), LostFound: lostFound}
	for f, value := range map[*os.File]*uint64{d: &j.Target, wrapper: &j.Stage, tree: &j.Tree} {
		if *value, err = offlineIno(f); err != nil {
			return zero, err
		}
	}
	entries, err := offlineList(wrapper, 3)
	if err != nil {
		return zero, err
	}
	for _, name := range entries {
		if name != "READY" && name != "opt" && (name != offlineJournal || !resume) {
			return zero, &offlinePathError{name, ErrOffline}
		}
	}
	moved := map[string]bool{}
	if resume {
		data, err := offlineReceipt(wrapper, offlineJournal, offlineJournalLimit)
		if err != nil {
			return zero, err
		}
		old, err := decodeOfflineJournal(key, data)
		if err != nil {
			return zero, err
		}
		if old.LostFound != j.LostFound || old.Version != j.Version || old.Digest != j.Digest || old.Filesystem != j.Filesystem || old.Target != j.Target || old.Stage != j.Stage || old.Tree != j.Tree || len(old.Objects) == 0 || len(old.Objects) >= MaxEntries {
			return zero, ErrOffline
		}
		j.Objects = old.Objects
		for name, object := range j.Objects {
			ino := object.Inode
			if !offlineName("opt/"+name) || strings.Contains(name, "/") || ino == 0 {
				return zero, ErrOffline
			}
			s, err := offlineLocate(tree, name)
			if err != nil {
				return zero, err
			}
			t, err := offlineLocate(d, name)
			if err != nil || !((s == ino && t == 0) || (s == 0 && t == ino)) {
				return zero, &offlinePathError{name, ErrOffline}
			}
			moved[name] = t == ino
		}
	}
	result, objects, metadata, err := verifyOfflinePromotion(ctx, archive, tree, d, mount, key, moved, resume, progress)
	if err != nil {
		return zero, err
	}
	if result.SHA256 != digest || len(objects) == 0 {
		return zero, ErrRestorePlan
	}
	if resume {
		if len(objects) != len(j.Objects) {
			return zero, ErrOffline
		}
		for name, ino := range objects {
			if j.Objects[name] != ino {
				return zero, &offlinePathError{name, ErrOffline}
			}
		}
	}
	left, err := offlineList(tree, MaxEntries)
	if err != nil {
		return zero, err
	}
	for _, name := range left {
		if objects[name].Inode == 0 || moved[name] {
			return zero, &offlinePathError{name, ErrOffline}
		}
	}
	target, err := offlineList(d, MaxEntries+3)
	if err != nil {
		return zero, err
	}
	for _, name := range target {
		if name == stage || name == archiveName || name == "lost+found" || moved[name] {
			continue
		}
		return zero, &offlinePathError{name, ErrOffline}
	}
	for name := range objects {
		if name == archiveName || name == stage {
			return zero, &offlinePathError{name, ErrOffline}
		}
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := stable(); err != nil {
			return err
		}
		ino, err := offlineLocate(d, stage)
		if err != nil || ino != j.Stage {
			return ErrOffline
		}
		ino, err = offlineLocate(wrapper, "opt")
		if err != nil || ino != j.Tree {
			return ErrOffline
		}
		ino, err = targetOfflineLostFound(d, mount)
		if err != nil || ino != j.LostFound {
			return &offlinePathError{"lost+found", ErrOffline}
		}
		return nil
	}
	if err = check(); err != nil {
		return zero, err
	}
	if !resume {
		j.Objects = objects
		if err = writeOfflineJournal(wrapper, j, key); err != nil {
			return zero, err
		}
	}
	ordered := make([]string, 0, len(objects))
	for name := range objects {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	for _, name := range ordered {
		if moved[name] {
			continue
		}
		if err = check(); err != nil {
			return zero, err
		}
		if ino, err := offlineLocate(tree, name); err != nil || ino != objects[name].Inode {
			return zero, &offlinePathError{name, ErrOffline}
		}
		if err = unix.Renameat2(int(tree.Fd()), name, int(d.Fd()), name, unix.RENAME_NOREPLACE); err != nil {
			return zero, &offlinePathError{name, err}
		}
		if err = errors.Join(d.Sync(), tree.Sync()); err != nil {
			return zero, err
		}
		placed, err := offlineLocate(d, name)
		if err != nil || placed != objects[name].Inode {
			return zero, &offlinePathError{name, ErrOffline}
		}
		if remaining, err := offlineLocate(tree, name); err != nil || remaining != 0 {
			return zero, &offlinePathError{name, ErrOffline}
		}
	}
	if err = check(); err != nil {
		return zero, err
	}
	if err = setOfflineMetadata(d, metadata); err != nil {
		return zero, err
	}
	return result, nil
}

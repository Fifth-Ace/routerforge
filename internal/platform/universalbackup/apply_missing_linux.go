//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func newName(i int) string { return fmt.Sprintf("new-%04d", i) }
func (j ApplyReceipt) createdAt(i int) (createdFile, bool) {
	for _, c := range j.Created {
		if c.Index == i {
			return c, true
		}
	}
	return createdFile{}, false
}

// Only ENOENT on the final component is accepted. A dangling symlink or
// directory is a conflict, not a missing file.
func (s Store) absentParent(a ApplyFile) (*os.File, error) {
	p, e := s.checkParent(a)
	if e != nil {
		return nil, e
	}
	f, e := openAt(p, filepath.Base(a.Path))
	if e == nil {
		f.Close()
	}
	if !errors.Is(e, syscall.ENOENT) {
		p.Close()
		return nil, ErrApplyConflict
	}
	return p, nil
}

// Prepare a complete private inode in the journal directory. The caller
// publishes and syncs its identity in PLAN.json before any live operation.
func (s Store) prepareNew(ctx context.Context, d *os.File, stage string, i int, a ApplyFile) (createdFile, error) {
	c := createdFile{Index: i}
	p, e := s.absentParent(a)
	if e != nil {
		return c, e
	}
	defer p.Close()
	pm, e := mountID(p)
	dm, de := mountID(d)
	if e != nil || de != nil || pm != dm {
		return c, ErrApplyConflict
	}
	src, e := s.stagedFile(stage, a.Path)
	if e != nil {
		return c, e
	}
	defer src.Close()
	out, e := os.OpenFile(filepath.Join(fdPath(d), newName(i)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return c, e
	}
	defer out.Close()
	if e = copyVerified(ctx, out, src, a.After, a.NewSize); e != nil {
		return c, e
	}
	if e = out.Chown(int(a.UID), int(a.GID)); e != nil {
		return c, e
	}
	if e = out.Chmod(0600); e != nil {
		return c, e
	}
	if n, xe := syscall.Listxattr(out.Name(), nil); n != 0 || xe != nil && !errors.Is(xe, syscall.ENOTSUP) {
		return c, ErrApplyConflict
	}
	if e = out.Sync(); e != nil {
		return c, e
	}
	st, e := out.Stat()
	if e != nil {
		return c, e
	}
	raw := st.Sys().(*syscall.Stat_t)
	c.Dev = uint64(raw.Dev)
	c.Ino = uint64(raw.Ino)
	if c.Dev != a.ParentDev || c.Ino == 0 || raw.Nlink != 1 {
		return c, ErrApplyConflict
	}
	return c, out.Close()
}

// An inode is only ours if its durable identity, contents and metadata match.
// Keep the private inode anchor until the journal is forgotten so inode
// reuse cannot cause rollback to delete an independently recreated file.
// Exactly one live link and one private anchor are allowed.
func verifiedNewAt(ctx context.Context, dir, parent *os.File, name string, a ApplyFile, c createdFile, allowAnchor bool) error {
	f, e := openAt(parent, name)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode() != 0600 {
		return ErrApplyConflict
	}
	raw := st.Sys().(*syscall.Stat_t)
	if uint64(raw.Dev) != c.Dev || uint64(raw.Ino) != c.Ino || raw.Uid != a.UID || raw.Gid != a.GID || st.Size() != a.NewSize {
		return ErrApplyConflict
	}
	if allowAnchor {
		if raw.Nlink != 2 {
			return ErrApplyConflict
		}
		anchor, e := openAt(dir, newName(c.Index))
		if e != nil {
			return ErrApplyConflict
		}
		as, e := anchor.Stat()
		anchor.Close()
		if e != nil || !os.SameFile(st, as) {
			return ErrApplyConflict
		}
	} else if raw.Nlink != 1 {
		return ErrApplyConflict
	}
	fm, e := mountID(f)
	pm, pe := mountID(parent)
	if e != nil || pe != nil || fm != pm {
		return ErrApplyConflict
	}
	if n, xe := syscall.Listxattr(fdPath(f), nil); n != 0 || xe != nil && !errors.Is(xe, syscall.ENOTSUP) {
		return ErrApplyConflict
	}
	r, e := os.Open(fdPath(f))
	if e != nil {
		return e
	}
	defer r.Close()
	h, n, e := hashOpen(ctx, r, MaxApplyBytes)
	if e != nil || h != a.After || n != a.NewSize {
		return ErrApplyConflict
	}
	return nil
}

func (s Store) verifyNew(ctx context.Context, d *os.File, a ApplyFile, c createdFile) (*os.File, error) {
	p, e := s.checkParent(a)
	if e != nil {
		return nil, e
	}
	if e = verifiedNewAt(ctx, d, p, filepath.Base(a.Path), a, c, true); e != nil {
		p.Close()
		return nil, e
	}
	return p, nil
}
func (s Store) publishNew(ctx context.Context, d *os.File, a ApplyFile, c createdFile) error {
	p, e := s.absentParent(a)
	if e != nil {
		return e
	}
	defer p.Close()
	if e = verifiedNewAt(ctx, d, d, newName(c.Index), a, c, false); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// link is atomic and never replaces an existing name (also on older Linux).
	if e = os.Link(filepath.Join(fdPath(d), newName(c.Index)), filepath.Join(fdPath(p), filepath.Base(a.Path))); e != nil {
		return e
	}
	if e = p.Sync(); e != nil {
		return e
	}
	if e = d.Sync(); e != nil {
		return e
	}
	return verifiedNewAt(ctx, d, p, filepath.Base(a.Path), a, c, true)
}
func (s Store) rollbackNew(ctx context.Context, d *os.File, a ApplyFile, c createdFile) error {
	p, e := s.checkParent(a)
	if e != nil {
		return e
	}
	defer p.Close()
	e = verifiedNewAt(ctx, d, p, filepath.Base(a.Path), a, c, true)
	if errors.Is(e, syscall.ENOENT) {
		return p.Sync()
	}
	if e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// The operator must keep unrelated writers quiescent, as for replacements.
	if e = syscall.Unlinkat(int(p.Fd()), filepath.Base(a.Path)); e != nil {
		return e
	}
	return p.Sync()
}

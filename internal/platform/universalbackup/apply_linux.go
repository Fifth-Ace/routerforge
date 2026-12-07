//go:build linux

package universalbackup

// Live restore is deliberately bounded to ordinary application data in existing safe directories.
// A durable safety journal precedes any replacement. This is not a filesystem
// snapshot: applications must be quiescent and concurrent root writers are not
// coordinated. A process crash leaves a journal for explicit recovery.
import (
	"context"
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
	"time"
)

const MaxApplyFiles = 64
const MaxApplyBytes int64 = 128 << 20
const maxApplyJournals = 8

var recoveryName = regexp.MustCompile(`^recovery-[0-9a-f]{32}$`)
var applyName = regexp.MustCompile(`^apply-[0-9a-f]{32}$`)
var ErrApplyConflict = errors.New("BACKUP_APPLY_CONFLICT_OR_UNSUPPORTED_PATH")
var ErrApplyRecovery = errors.New("BACKUP_APPLY_RECOVERY_REQUIRED")

type ApplyFile struct {
	Path      string `json:"path"`
	Before    string `json:"before"`
	After     string `json:"after"`
	OldSize   int64  `json:"old_size"`
	NewSize   int64  `json:"new_size"`
	Mode      uint32 `json:"mode"`
	UID       uint32 `json:"uid"`
	GID       uint32 `json:"gid"`
	Dev       uint64 `json:"dev"`
	Ino       uint64 `json:"ino"`
	ParentDev uint64 `json:"parent_dev"`
	ParentIno uint64 `json:"parent_ino"`
	Missing   bool   `json:"missing,omitempty"`
}
type ApplyConflict struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}
type ApplyPlan struct {
	Conflicts   []ApplyConflict  `json:"conflicts,omitempty"`
	Directories []ApplyDirectory `json:"directories,omitempty"`
	Stage       string           `json:"stage"`
	Files       []ApplyFile      `json:"files"`
	Digest      string           `json:"digest"`
}
type ApplyReceipt struct {
	ID      string        `json:"id"`
	State   string        `json:"state"`
	Plan    ApplyPlan     `json:"plan"`
	Created []createdFile `json:"created,omitempty"`
}

// Durable identity of the prepared inode, recorded before publishing a new file.
type createdFile struct {
	Index int    `json:"index"`
	Dev   uint64 `json:"dev"`
	Ino   uint64 `json:"ino"`
}
type applySummary struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

func allowedLivePath(p string) bool {
	if !permittedName(p) {
		return false
	}
	var rel string
	switch {
	case strings.HasPrefix(p, "opt/etc/"):
		rel = strings.TrimPrefix(p, "opt/etc/")
	case strings.HasPrefix(p, "opt/var/lib/"):
		rel = strings.TrimPrefix(p, "opt/var/lib/")
	default:
		return false
	}
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		return false
	}
	// Do not write package, platform, startup, authentication or RouterForge data.
	switch strings.ToLower(parts[0]) {
	case "init.d", "opkg", "routerforge", "ssh", "dropbear", "ssl", "pki", "sudoers.d", "cron.d", "crontabs", "systemd", "pam.d", "ld.so.conf.d", "profile.d", "rc.d", "etc", "root":
		return false
	}
	for _, part := range parts {
		if strings.HasPrefix(part, ".") || strings.HasPrefix(strings.ToLower(part), "routerforge") {
			return false
		}
	}
	return true
}

func hashOpen(ctx context.Context, f *os.File, limit int64) (string, int64, error) {
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() > limit {
		return "", 0, ErrApplyConflict
	}
	if _, e = f.Seek(0, 0); e != nil {
		return "", 0, e
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(contextReader{ctx, f}, limit+1))
	if e != nil {
		return "", 0, e
	}
	after, e := f.Stat()
	if e != nil || n != before.Size() || n > limit || !same(before, after) {
		return "", 0, ErrApplyConflict
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (s Store) liveParent(p string) (*os.File, error) {
	if !allowedLivePath(p) {
		return nil, ErrApplyConflict
	}
	target := filepath.Join(s.Root, strings.TrimPrefix(p, "opt/"))
	if within(s.Dir, target) {
		return nil, ErrApplyConflict
	}
	return s.safeLiveDir(filepath.Dir(target))
}

func (s Store) safeLiveDir(parent string) (*os.File, error) {
	if !within(s.Root, parent) || parent != filepath.Clean(parent) || within(s.Dir, parent) {
		return nil, ErrApplyConflict
	}
	// All relative ancestors must be owned by the daemon user and not writable
	// by other users. selected also rejects symlinks and mount crossings.
	for q := parent; ; q = filepath.Dir(q) {
		f, e := selected(s.Root, q)
		if e != nil {
			return nil, e
		}
		st, e := f.Stat()
		f.Close()
		if e != nil || !st.IsDir() {
			return nil, ErrApplyConflict
		}
		raw, ok := st.Sys().(*syscall.Stat_t)
		if !ok || raw.Uid != uint32(os.Geteuid()) || st.Mode().Perm()&0022 != 0 {
			return nil, ErrApplyConflict
		}
		if q == s.Root {
			break
		}
	}
	f, e := selected(s.Root, parent)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return os.Open(fdPath(f))
}
func liveFile(parent *os.File, p string) (*os.File, os.FileInfo, error) {
	f, e := openAt(parent, filepath.Base(p))
	if e != nil {
		return nil, nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || st.Mode().Perm()&0111 != 0 {
		return nil, nil, ErrApplyConflict
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || raw.Nlink != 1 {
		return nil, nil, ErrApplyConflict
	}
	mid, e := mountID(f)
	pid, pe := mountID(parent)
	if e != nil || pe != nil || mid != pid {
		return nil, nil, ErrApplyConflict
	}
	// Replacing an inode would discard ACLs/xattrs. Do not silently lose them.
	n, e := syscall.Listxattr(fdPath(f), nil)
	if n != 0 || e != nil && !errors.Is(e, syscall.ENOTSUP) {
		return nil, nil, ErrApplyConflict
	}
	r, e := os.Open(fdPath(f))
	return r, st, e
}
func (s Store) stagedFile(stage, p string) (*os.File, error) {
	if !recoveryName.MatchString(stage) || !permittedName(p) || !within("opt", p) {
		return nil, ErrApplyConflict
	}
	f, e := selected(s.Root, filepath.Join(s.Dir, stage, p))
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return nil, ErrApplyConflict
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || raw.Uid != uint32(os.Geteuid()) || raw.Nlink != 1 {
		return nil, ErrApplyConflict
	}
	return os.Open(fdPath(f))
}
func digestPlan(p ApplyPlan) string {
	p.Digest = ""
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (s Store) PreviewApply(ctx context.Context, stage string) (ApplyPlan, error) {
	plan := ApplyPlan{Stage: stage, Files: []ApplyFile{}}
	if !recoveryName.MatchString(stage) {
		return plan, ErrApplyConflict
	}
	d, e := s.dir(false)
	if e != nil {
		return plan, e
	}
	defer d.Close()
	stageDir, e := openPrivateStage(d, stage)
	if e != nil {
		return plan, e
	}
	defer stageDir.Close()
	receiptFile, e := privateFile(stageDir, "RECOVERY-MANIFEST.json")
	if e != nil {
		return plan, e
	}
	defer receiptFile.Close()
	raw, e := io.ReadAll(io.LimitReader(receiptFile, (8<<20)+1))
	if e != nil || len(raw) > 8<<20 {
		return plan, ErrApplyConflict
	}
	var receipt struct {
		Entries []Entry `json:"entries"`
		Archive string  `json:"archive"`
		SHA256  string  `json:"sha256"`
	}
	if json.Unmarshal(raw, &receipt) != nil || !validArchive.MatchString(receipt.Archive) || !validDigest(receipt.SHA256) || len(receipt.Entries) > MaxEntries || validateTree(Manifest{Entries: receipt.Entries}) != nil {
		return plan, ErrApplyConflict
	}
	seen := map[string]bool{}
	directories := map[string]ApplyDirectory{}
	var total int64
	count := 0
	conflict := func(p, reason string) { plan.Conflicts = append(plan.Conflicts, ApplyConflict{p, reason}) }
	for _, entry := range receipt.Entries {
		if e = ctx.Err(); e != nil {
			return plan, e
		}
		if seen[entry.Path] {
			return plan, ErrApplyConflict
		}
		seen[entry.Path] = true
		if entry.Directory {
			continue
		}
		count++
		if count > MaxApplyFiles {
			conflict(entry.Path, "SELECTION_LIMIT")
			return plan, ErrApplyConflict
		}
		if !allowedLivePath(entry.Path) {
			conflict(entry.Path, "UNSUPPORTED_PATH")
			continue
		}
		if !validDigest(entry.SHA256) || entry.Size < 0 || entry.Size > MaxApplyBytes {
			conflict(entry.Path, "INVALID_OR_LARGE_ENTRY")
			continue
		}
		src, e := s.stagedFile(stage, entry.Path)
		if e != nil {
			conflict(entry.Path, "STAGED_FILE_UNAVAILABLE")
			continue
		}
		after, n, e := hashOpen(ctx, src, MaxApplyBytes)
		src.Close()
		if e != nil || after != entry.SHA256 || n != entry.Size {
			conflict(entry.Path, "STAGED_CONTENT_CHANGED")
			continue
		}
		parent, e := s.liveParent(entry.Path)
		if e != nil {
			if errors.Is(e, syscall.ENOENT) {
				missing, de := s.missingApplyDirectories(entry.Path)
				if errors.Is(de, ErrLimit) {
					conflict(entry.Path, "SELECTION_LIMIT")
					return plan, ErrApplyConflict
				}
				if de == nil && len(missing) > 0 {
					if entry.Mode < 0 || entry.Mode&^0777 != 0 || entry.Mode&0111 != 0 {
						conflict(entry.Path, "UNSUPPORTED_NEW_MODE")
						continue
					}
					total += n
					if total > MaxApplyBytes {
						conflict(entry.Path, "SELECTION_LIMIT")
						return plan, ErrApplyConflict
					}
					for _, row := range missing {
						if previous, ok := directories[row.Path]; ok && previous != row {
							return plan, ErrApplyConflict
						}
						directories[row.Path] = row
						if len(directories) > MaxApplyDirectories {
							conflict(entry.Path, "SELECTION_LIMIT")
							return plan, ErrApplyConflict
						}
					}
					// Pending files bind the staged content to the directory plan,
					// but cannot be applied until a fresh ordinary preview succeeds.
					plan.Files = append(plan.Files, ApplyFile{Path: entry.Path, After: after, NewSize: n, Mode: 0600, UID: uint32(os.Geteuid()), GID: uint32(os.Getegid()), Missing: true})
					conflict(entry.Path, "MISSING_PARENT_PREPARATION")
					continue
				}
			}
			conflict(entry.Path, "UNSAFE_OR_MISSING_PARENT")
			continue
		}
		ps, e := parent.Stat()
		if e != nil {
			parent.Close()
			conflict(entry.Path, "UNSAFE_OR_MISSING_PARENT")
			continue
		}
		pr := ps.Sys().(*syscall.Stat_t)
		live, st, e := liveFile(parent, entry.Path)
		parent.Close()
		if errors.Is(e, syscall.ENOENT) {
			// The archive has no UID/GID. New files get explicit conservative
			// private permissions, never executable or special mode bits.
			if entry.Mode < 0 || entry.Mode&^0777 != 0 || entry.Mode&0111 != 0 {
				conflict(entry.Path, "UNSUPPORTED_NEW_MODE")
				continue
			}
			total += n
			if total > MaxApplyBytes {
				conflict(entry.Path, "SELECTION_LIMIT")
				return plan, ErrApplyConflict
			}
			plan.Files = append(plan.Files, ApplyFile{Path: entry.Path, After: after, NewSize: n, Mode: 0600, UID: uint32(os.Geteuid()), GID: uint32(os.Getegid()), ParentDev: uint64(pr.Dev), ParentIno: uint64(pr.Ino), Missing: true})
			continue
		}
		if e != nil {
			conflict(entry.Path, "UNSAFE_OR_MISSING_TARGET")
			continue
		}
		before, size, e := hashOpen(ctx, live, MaxApplyBytes)
		live.Close()
		if e != nil {
			conflict(entry.Path, "TARGET_UNAVAILABLE_OR_CHANGED")
			continue
		}
		r := st.Sys().(*syscall.Stat_t)
		total += size + n
		if total > MaxApplyBytes {
			conflict(entry.Path, "SELECTION_LIMIT")
			return plan, ErrApplyConflict
		}
		plan.Files = append(plan.Files, ApplyFile{entry.Path, before, after, size, n, uint32(st.Mode().Perm()), r.Uid, r.Gid, uint64(r.Dev), uint64(r.Ino), uint64(pr.Dev), uint64(pr.Ino), false})
	}
	sort.Slice(plan.Files, func(i, j int) bool { return plan.Files[i].Path < plan.Files[j].Path })
	for _, row := range directories {
		plan.Directories = append(plan.Directories, row)
	}
	sort.Slice(plan.Directories, func(i, j int) bool { return plan.Directories[i].Path < plan.Directories[j].Path })
	if len(plan.Conflicts) > 0 || len(plan.Files) == 0 {
		if canPrepareDirectories(plan) {
			plan.Digest = digestPlan(plan)
		}
		return plan, ErrApplyConflict
	}
	plan.Digest = digestPlan(plan)
	return plan, nil
}

func (s Store) checkParent(a ApplyFile) (*os.File, error) {
	parent, e := s.liveParent(a.Path)
	if e != nil {
		return nil, e
	}
	ps, e := parent.Stat()
	if e != nil {
		parent.Close()
		return nil, e
	}
	pr := ps.Sys().(*syscall.Stat_t)
	if uint64(pr.Dev) != a.ParentDev || uint64(pr.Ino) != a.ParentIno {
		parent.Close()
		return nil, ErrApplyConflict
	}
	return parent, nil
}
func (s Store) checkLive(ctx context.Context, a ApplyFile, expected string, exact bool) (*os.File, *os.File, error) {
	parent, e := s.checkParent(a)
	if e != nil {
		return nil, nil, e
	}
	fail := func() (*os.File, *os.File, error) { parent.Close(); return nil, nil, ErrApplyConflict }
	f, st, e := liveFile(parent, a.Path)
	if e != nil {
		return fail()
	}
	r := st.Sys().(*syscall.Stat_t)
	if uint32(st.Mode().Perm()) != a.Mode || r.Uid != a.UID || r.Gid != a.GID || exact && (uint64(r.Dev) != a.Dev || uint64(r.Ino) != a.Ino) {
		f.Close()
		return fail()
	}
	hash, _, e := hashOpen(ctx, f, MaxApplyBytes)
	if e != nil || hash != expected {
		f.Close()
		return fail()
	}
	return parent, f, nil
}
func copyVerified(ctx context.Context, dst, src *os.File, digest string, size int64) error {
	if _, e := src.Seek(0, 0); e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(dst, h), io.LimitReader(contextReader{ctx, src}, size+1))
	if e != nil {
		return e
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != digest {
		return ErrApplyConflict
	}
	return nil
}
func saveApplyReceipt(dir *os.File, j ApplyReceipt) error {
	raw, e := json.Marshal(j)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(fdPath(dir), ".receipt-")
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
	if e = os.Rename(f.Name(), filepath.Join(fdPath(dir), "PLAN.json")); e != nil {
		return e
	}
	return dir.Sync()
}
func loadApplyReceipt(dir *os.File, id string) (ApplyReceipt, error) {
	var j ApplyReceipt
	f, e := privateFile(dir, "PLAN.json")
	if e != nil {
		return j, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil || json.Unmarshal(b, &j) != nil || j.ID != id || !recoveryName.MatchString(j.Plan.Stage) || len(j.Plan.Files) == 0 || len(j.Plan.Files) > MaxApplyFiles || len(j.Plan.Conflicts) != 0 || len(j.Plan.Directories) != 0 || j.Plan.Digest != digestPlan(j.Plan) {
		return j, ErrApplyRecovery
	}
	switch j.State {
	case "applying", "committed", "rolled_back", "recovery_required":
	default:
		return j, ErrApplyRecovery
	}
	seen := map[string]bool{}
	identities := map[int]createdFile{}
	for _, c := range j.Created {
		if c.Index < 0 || c.Index >= len(j.Plan.Files) || !j.Plan.Files[c.Index].Missing || c.Ino == 0 || c.Dev != j.Plan.Files[c.Index].ParentDev {
			return j, ErrApplyRecovery
		}
		if _, ok := identities[c.Index]; ok {
			return j, ErrApplyRecovery
		}
		identities[c.Index] = c
	}
	var total int64
	for i, a := range j.Plan.Files {
		if a.Missing {
			if _, ok := identities[i]; !ok || a.Before != "" || a.OldSize != 0 || a.Dev != 0 || a.Ino != 0 || a.Mode != 0600 {
				return j, ErrApplyRecovery
			}
		} else if !validDigest(a.Before) {
			return j, ErrApplyRecovery
		}
		if !allowedLivePath(a.Path) || seen[a.Path] || !validDigest(a.After) || a.OldSize < 0 || a.NewSize < 0 || a.OldSize > MaxApplyBytes || a.NewSize > MaxApplyBytes || a.Mode&^0777 != 0 || a.Mode&0111 != 0 {
			return j, ErrApplyRecovery
		}
		seen[a.Path] = true
		total += a.OldSize + a.NewSize
		if total > MaxApplyBytes {
			return j, ErrApplyRecovery
		}
	}
	return j, nil
}
func openApplyDir(d *os.File, id string) (*os.File, error) {
	if !applyName.MatchString(id) {
		return nil, ErrApplyConflict
	}
	return openOwnedPrivateDir(d, id)
}
func openPrivateStage(d *os.File, id string) (*os.File, error) {
	if !recoveryName.MatchString(id) {
		return nil, ErrApplyConflict
	}
	return openOwnedPrivateDir(d, id)
}
func openOwnedPrivateDir(d *os.File, id string) (*os.File, error) {
	f, e := openAt(d, id)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return nil, ErrApplyRecovery
	}
	raw := st.Sys().(*syscall.Stat_t)
	if raw.Uid != uint32(os.Geteuid()) {
		return nil, ErrApplyRecovery
	}
	a, e := mountID(d)
	b, be := mountID(f)
	if e != nil || be != nil || a != b {
		return nil, ErrApplyRecovery
	}
	return os.Open(fdPath(f))
}
func (s Store) ApplyJournals() ([]applySummary, error) {
	out := []applySummary{}
	d, e := s.dir(false)
	if os.IsNotExist(e) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	names, e := d.Readdirnames(256)
	if e != nil && e != io.EOF || len(names) >= 256 {
		return nil, ErrLimit
	}
	for _, id := range names {
		if !applyName.MatchString(id) {
			continue
		}
		state := "recovery_required"
		dir, e := openApplyDir(d, id)
		if e == nil {
			j, e := loadApplyReceipt(dir, id)
			dir.Close()
			if e == nil {
				state = j.State
			}
		}
		out = append(out, applySummary{id, state})
	}
	return out, nil
}
func (s Store) replaceLive(ctx context.Context, a ApplyFile, src *os.File, before, after string, size int64, exact bool) error {
	parent, old, e := s.checkLive(ctx, a, before, exact)
	if e != nil {
		return e
	}
	defer parent.Close()
	defer old.Close()
	temp, e := os.CreateTemp(fdPath(parent), ".rf-restore-")
	if e != nil {
		return e
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if e = copyVerified(ctx, temp, src, after, size); e != nil {
		return e
	}
	if e = temp.Chown(int(a.UID), int(a.GID)); e != nil {
		return e
	}
	if e = temp.Chmod(os.FileMode(a.Mode)); e != nil {
		return e
	}
	if n, xe := syscall.Listxattr(temp.Name(), nil); n != 0 || xe != nil && !errors.Is(xe, syscall.ENOTSUP) {
		return ErrApplyConflict
	}
	if e = temp.Sync(); e != nil {
		return e
	}
	if e = temp.Close(); e != nil {
		return e
	}
	// Revalidate the live path and parent again immediately before replacement.
	p2, f2, e := s.checkLive(ctx, a, before, exact)
	if e != nil {
		return e
	}
	f2.Close()
	p2.Close()
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = os.Rename(temp.Name(), filepath.Join(fdPath(parent), filepath.Base(a.Path))); e != nil {
		return e
	}
	if e = parent.Sync(); e != nil {
		return e
	}
	p3, f3, e := s.checkLive(ctx, a, after, false)
	if e == nil {
		f3.Close()
		p3.Close()
	}
	return e
}
func oldName(i int) string { return fmt.Sprintf("old-%04d", i) }

// Apply uses a plan digest from an immediately preceding preview. The journal
// is synced before the first live write. A returned journal is retained even
// on failure; a crash is explicitly recoverable, not silently retried.
func (s Store) Apply(ctx context.Context, stage, digest string, progress Progress) (ApplyReceipt, error) {
	j := ApplyReceipt{}
	if !validDigest(digest) {
		return j, ErrApplyConflict
	}
	plan, e := s.PreviewApply(ctx, stage)
	if e != nil || plan.Digest != digest {
		return j, ErrApplyConflict
	}
	d, e := s.dir(false)
	if e != nil {
		return j, e
	}
	defer d.Close()
	if e = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return j, ErrApplyConflict
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	existing, e := s.ApplyJournals()
	if e != nil {
		return j, e
	}
	if len(existing) >= maxApplyJournals {
		return j, ErrLimit
	}
	for _, x := range existing {
		if x.State != "committed" && x.State != "rolled_back" {
			return j, ErrApplyRecovery
		}
	}
	var total uint64 = 32 << 20
	for _, a := range plan.Files {
		total += uint64(a.OldSize + a.NewSize)
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(fdPath(d), &fs) != nil || fs.Bsize <= 0 || uint64(fs.Bavail)*uint64(fs.Bsize) < total {
		return j, ErrStorage
	}
	id, e := randomName("apply-", "")
	if e != nil {
		return j, e
	}
	j = ApplyReceipt{ID: id, State: "preparing", Plan: plan}
	if e = os.Mkdir(filepath.Join(fdPath(d), id), 0700); e != nil {
		return j, e
	}
	dir, e := openApplyDir(d, id)
	if e != nil {
		return j, e
	}
	defer dir.Close()
	prepared := false
	defer func() {
		if !prepared {
			_ = os.RemoveAll(filepath.Join(fdPath(d), id))
			_ = d.Sync()
		}
	}()
	for i, a := range plan.Files {
		if a.Missing {
			c, e := s.prepareNew(ctx, dir, stage, i, a)
			if e != nil {
				return ApplyReceipt{}, e
			}
			j.Created = append(j.Created, c)
			continue
		}
		p, f, e := s.checkLive(ctx, a, a.Before, true)
		if e != nil {
			return ApplyReceipt{}, e
		}
		p.Close()
		out, e := os.OpenFile(filepath.Join(fdPath(dir), oldName(i)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			f.Close()
			return ApplyReceipt{}, e
		}
		e = copyVerified(ctx, out, f, a.Before, a.OldSize)
		f.Close()
		if e == nil {
			e = out.Sync()
		}
		ce := out.Close()
		if e != nil {
			return ApplyReceipt{}, e
		}
		if ce != nil {
			return ApplyReceipt{}, ce
		}
	}
	j.State = "applying"
	if e = saveApplyReceipt(dir, j); e != nil {
		return ApplyReceipt{}, e
	}
	if e = d.Sync(); e != nil {
		return ApplyReceipt{}, e
	}
	prepared = true
	var done int64
	for i, a := range plan.Files {
		if a.Missing {
			c, ok := j.createdAt(i)
			if !ok {
				e = ErrApplyRecovery
				break
			}
			if e = s.publishNew(ctx, dir, a, c); e != nil {
				break
			}
		} else if a.Before != a.After {
			src, se := s.stagedFile(stage, a.Path)
			if se == nil {
				se = s.replaceLive(ctx, a, src, a.Before, a.After, a.NewSize, true)
				src.Close()
			}
			if se != nil {
				e = se
				break
			}
		}
		done += a.NewSize
		if progress != nil {
			progress(i+1, done)
		}
		if e = ctx.Err(); e != nil {
			break
		}
	}
	if e == nil {
		for i, a := range plan.Files {
			if a.Missing {
				c, ok := j.createdAt(i)
				if !ok {
					e = ErrApplyRecovery
					break
				}
				p, ve := s.verifyNew(ctx, dir, a, c)
				if ve != nil {
					e = ve
					break
				}
				p.Close()
				continue
			}
			p, f, ve := s.checkLive(ctx, a, a.After, false)
			if ve != nil {
				e = ve
				break
			}
			f.Close()
			p.Close()
		}
	}
	if e == nil {
		j.State = "committed"
		if e = saveApplyReceipt(dir, j); e == nil {
			return j, nil
		}
	}
	// Cancellation must not cancel the rollback. Refuse to overwrite any file
	// whose content no longer matches either journaled value.
	rollbackCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	j, re := s.rollbackLocked(rollbackCtx, dir, j)
	if re != nil {
		return j, ErrApplyRecovery
	}
	return j, e
}
func (s Store) rollbackLocked(ctx context.Context, dir *os.File, j ApplyReceipt) (ApplyReceipt, error) {
	j.State = "recovery_required"
	if e := saveApplyReceipt(dir, j); e != nil {
		return j, ErrApplyRecovery
	}
	failed := false
	for i := len(j.Plan.Files) - 1; i >= 0; i-- {
		a := j.Plan.Files[i]
		if a.Missing {
			c, ok := j.createdAt(i)
			if !ok || s.rollbackNew(ctx, dir, a, c) != nil {
				failed = true
			}
			continue
		}
		p, f, e := s.checkLive(ctx, a, a.Before, false)
		if e == nil {
			f.Close()
			if p.Sync() != nil {
				failed = true
			}
			p.Close()
			continue
		}
		src, e := privateFile(dir, oldName(i))
		if e != nil {
			failed = true
			continue
		}
		e = s.replaceLive(ctx, a, src, a.After, a.Before, a.OldSize, false)
		src.Close()
		if e != nil {
			failed = true
		}
	}
	if failed {
		return j, ErrApplyRecovery
	}

	j.State = "rolled_back"
	if e := saveApplyReceipt(dir, j); e != nil {
		j.State = "recovery_required"
		return j, ErrApplyRecovery
	}
	return j, nil
}
func (s Store) RollbackApply(ctx context.Context, id string) (ApplyReceipt, error) {
	d, e := s.dir(false)
	if e != nil {
		return ApplyReceipt{}, e
	}
	defer d.Close()
	if e = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return ApplyReceipt{}, ErrApplyConflict
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	dir, e := openApplyDir(d, id)
	if e != nil {
		return ApplyReceipt{}, e
	}
	defer dir.Close()
	j, e := loadApplyReceipt(dir, id)
	if e != nil {
		return j, e
	}
	switch j.State {
	case "applying", "committed", "recovery_required":
	default:
		return j, ErrApplyConflict
	}
	return s.rollbackLocked(ctx, dir, j)
}

// ForgetApply only removes a completed safety copy after explicit operator
// confirmation. Incomplete or unreadable journals are never removed here.
func (s Store) ForgetApply(id string) error {
	d, e := s.dir(false)
	if e != nil {
		return e
	}
	defer d.Close()
	if e = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return ErrApplyConflict
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	dir, e := openApplyDir(d, id)
	if e != nil {
		return e
	}
	j, e := loadApplyReceipt(dir, id)
	dir.Close()
	if e != nil {
		return e
	}
	if j.State != "committed" && j.State != "rolled_back" {
		return ErrApplyRecovery
	}
	if e = os.RemoveAll(filepath.Join(fdPath(d), id)); e != nil {
		return e
	}
	return d.Sync()
}

// RecoveryStages lists only published, private extraction directories.
func (s Store) RecoveryStages() ([]string, error) {
	out := []string{}
	d, e := s.dir(false)
	if os.IsNotExist(e) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	names, e := d.Readdirnames(256)
	if e != nil && e != io.EOF || len(names) >= 256 {
		return nil, ErrLimit
	}
	for _, id := range names {
		if !recoveryName.MatchString(id) {
			continue
		}
		f, e := openPrivateStage(d, id)
		if e != nil {
			return nil, e
		}
		f.Close()
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

//go:build linux

package universalbackup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

// currentSwap is the on-volume namespace transaction for a *quiesced* /opt.
// This is an internal primitive, not an API for replacing running services.
// The caller must stage and authenticate the RFF, provide a boot guard in both
// etc trees, ensure no nested mounts or other writers, and verify all contents
// before releasing the guard. The persistent workspace is never exchanged.
const currentSwapWork = ".rf-current-restore"
const currentSwapPlanFile = "namespace-plan.json"
const currentSwapReverseFile = "namespace-rollback.json"
const currentSwapMaxNames = 4096
const currentSwapMaxReceipt = 2 << 20

type currentSwapEntry struct {
	Name     string
	Old, New uint64
}
type currentSwapPlan struct {
	Version                      int
	FSID                         string
	Live, Work, Stage, LostFound uint64
	Entries                      []currentSwapEntry
}
type currentSwapReceipt struct {
	Payload json.RawMessage
	MAC     string
}
type currentSwapLayout struct {
	live, work, stage *os.File
	mount             string
	dev               uint64
	fsid              string
}
type currentSwapPosition struct{ Live, Stage uint64 }

func currentSwapName(s string) bool {
	return s != "" && s != "." && s != ".." && s != "lost+found" && len(s) <= 255 && !strings.HasPrefix(s, ".rf-") && !strings.HasPrefix(s, ".rff-") && !strings.HasPrefix(s, "rff-restored-") && !strings.ContainsAny(s, "/\\\x00\r\n")
}
func currentSwapMount(f *os.File) (string, error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
	if e != nil {
		return "", e
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "mnt_id:") {
			v := strings.TrimSpace(strings.TrimPrefix(l, "mnt_id:"))
			if v != "" {
				return v, nil
			}
		}
	}
	return "", fmt.Errorf("missing mount identity")
}
func currentSwapStat(f *os.File) (unix.Stat_t, error) {
	var s unix.Stat_t
	e := unix.Fstat(int(f.Fd()), &s)
	return s, e
}
func currentSwapOpen(p *os.File, n string, flags int) (*os.File, error) {
	fd, e := unix.Openat(int(p.Fd()), n, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(fd), n), nil
}
func currentSwapInode(l currentSwapLayout, p *os.File, n string) (uint64, error) {
	f, e := currentSwapOpen(p, n, unix.O_PATH)
	if errors.Is(e, unix.ENOENT) {
		return 0, nil
	}
	if e != nil {
		return 0, e
	}
	defer f.Close()
	s, e := currentSwapStat(f)
	if e != nil {
		return 0, e
	}
	m, e := currentSwapMount(f)
	if e != nil || m != l.mount || uint64(s.Dev) != l.dev {
		return 0, fmt.Errorf("foreign mount at %q", n)
	}
	return s.Ino, nil
}
func currentSwapDir(l currentSwapLayout, p *os.File, n string, private bool) (*os.File, error) {
	f, e := currentSwapOpen(p, n, unix.O_RDONLY|unix.O_DIRECTORY)
	if e != nil {
		return nil, e
	}
	s, e := currentSwapStat(f)
	m, me := currentSwapMount(f)
	if e != nil || me != nil || m != l.mount || uint64(s.Dev) != l.dev || s.Uid != 0 || s.Mode&0022 != 0 || (private && s.Mode&0777 != 0700) {
		f.Close()
		return nil, fmt.Errorf("unsafe directory %q", n)
	}
	return f, nil
}
func currentSwapOpenLayout(live *os.File) (currentSwapLayout, error) {
	var l currentSwapLayout
	if os.Geteuid() != 0 {
		return l, fmt.Errorf("root required")
	}
	l.live = live
	st, e := currentSwapStat(live)
	if e != nil {
		return l, e
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || st.Mode&0022 != 0 {
		return l, fmt.Errorf("unsafe live root")
	}
	l.dev = uint64(st.Dev)
	l.mount, e = currentSwapMount(live)
	if e != nil {
		return l, e
	}
	var fs unix.Statfs_t
	if e = unix.Fstatfs(int(live.Fd()), &fs); e != nil {
		return l, e
	}
	l.fsid = fmt.Sprint(fs.Fsid)
	l.work, e = currentSwapDir(l, live, currentSwapWork, true)
	if e != nil {
		return l, e
	}
	l.stage, e = currentSwapDir(l, l.work, "opt", false)
	if e != nil {
		l.work.Close()
		return l, e
	}
	return l, nil
}
func (l currentSwapLayout) close() { l.stage.Close(); l.work.Close() }
func currentSwapNames(d *os.File) ([]string, error) {
	f, e := currentSwapOpen(d, ".", unix.O_RDONLY|unix.O_DIRECTORY)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	ns, e := f.Readdirnames(currentSwapMaxNames + 1)
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, e
	}
	if len(ns) > currentSwapMaxNames {
		return nil, fmt.Errorf("namespace limit")
	}
	return ns, nil
}
func currentSwapNative(l currentSwapLayout, p *os.File) (uint64, error) {
	i, e := currentSwapInode(l, p, "lost+found")
	if e != nil || i == 0 {
		return i, e
	}
	f, e := currentSwapDir(l, p, "lost+found", true)
	if e != nil {
		return 0, e
	}
	defer f.Close()
	ns, e := currentSwapNames(f)
	if e != nil || len(ns) != 0 {
		return 0, fmt.Errorf("nonempty native lost+found")
	}
	return i, nil
}
func currentSwapIdentity(l currentSwapLayout) (currentSwapPlan, error) {
	var p currentSwapPlan
	p.Version = 1
	p.FSID = l.fsid
	for _, x := range []struct {
		f *os.File
		v *uint64
	}{{l.live, &p.Live}, {l.work, &p.Work}, {l.stage, &p.Stage}} {
		s, e := currentSwapStat(x.f)
		if e != nil {
			return p, e
		}
		*x.v = s.Ino
	}
	if p.Live == p.Work || p.Live == p.Stage || p.Work == p.Stage {
		return p, fmt.Errorf("directory alias")
	}
	var e error
	p.LostFound, e = currentSwapNative(l, l.live)
	if e != nil {
		return p, e
	}
	if _, e = currentSwapNative(l, l.stage); e != nil {
		return p, e
	}
	return p, nil
}
func currentSwapScan(l currentSwapLayout) (map[string]currentSwapPosition, error) {
	out := map[string]currentSwapPosition{}
	for _, side := range []struct {
		f    *os.File
		live bool
	}{{l.live, true}, {l.stage, false}} {
		ns, e := currentSwapNames(side.f)
		if e != nil {
			return nil, e
		}
		for _, n := range ns {
			if n == "lost+found" || (side.live && n == currentSwapWork) {
				continue
			}
			if !currentSwapName(n) {
				return nil, fmt.Errorf("reserved or unsafe name %q", n)
			}
			i, e := currentSwapInode(l, side.f, n)
			if side.live && n == ".webdav-temp" && e == nil && i == 0 {
				continue // Native WebDAV can remove its volatile directory between reads.
			}
			if e != nil || i == 0 {
				return nil, fmt.Errorf("unstable name %q: %v", n, e)
			}
			v := out[n]
			if side.live {
				v.Live = i
			} else {
				v.Stage = i
			}
			out[n] = v
		}
	}
	if len(out) > currentSwapMaxNames {
		return nil, fmt.Errorf("namespace limit")
	}
	return out, nil
}
func currentSwapValidate(p currentSwapPlan, actual map[string]currentSwapPosition, reverse bool) (*currentSwapEntry, error) {
	if len(p.Entries) > len(actual) || len(actual) > currentSwapMaxNames {
		return nil, fmt.Errorf("namespace mismatch")
	}
	seen := map[string]bool{}
	oldIDs, newIDs := map[uint64]bool{}, map[uint64]bool{}
	var next *currentSwapEntry
	for _, e := range p.Entries {
		if !currentSwapName(e.Name) || seen[e.Name] || (e.Old == 0 && e.New == 0) {
			return nil, fmt.Errorf("invalid plan name")
		}
		seen[e.Name] = true
		if e.Old != 0 {
			oldIDs[e.Old] = true
		}
		if e.New != 0 {
			newIDs[e.New] = true
		}
		a, ok := actual[e.Name]
		initial := currentSwapPosition{e.Old, e.New}
		final := currentSwapPosition{e.New, e.Old}
		if !ok || (a != initial && a != final) {
			return nil, fmt.Errorf("unexpected placement %q", e.Name)
		}
		want := final
		if reverse {
			want = initial
		}
		if a != want && next == nil {
			x := e
			next = &x
		}
	}
	for n, pos := range actual {
		if !seen[n] && !(n == ".webdav-temp" && pos.Live != 0 && pos.Stage == 0) {
			return nil, fmt.Errorf("unexpected placement %q", n)
		}
	}
	for n := range oldIDs {
		if newIDs[n] {
			return nil, fmt.Errorf("old/new inode alias")
		}
	}
	return next, nil
}
func currentSwapMAC(key []byte, label string, payload []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("RF/current-restore/v1/" + label + "\x00"))
	h.Write(payload)
	return h.Sum(nil)
}
func currentSwapSave(d *os.File, name string, key []byte, value any) error {
	if len(key) != 32 {
		return fmt.Errorf("invalid transaction key")
	}
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	raw, e := json.Marshal(currentSwapReceipt{b, hex.EncodeToString(currentSwapMAC(key, name, b))})
	if e != nil || len(raw) > currentSwapMaxReceipt {
		return fmt.Errorf("invalid receipt")
	}
	// No truncation or replacement of an existing journal. Durable rename after fsync.
	f, e := os.CreateTemp(fmt.Sprintf("/proc/self/fd/%d", d.Fd()), ".receipt-")
	if e != nil {
		return e
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = unix.Renameat2(unix.AT_FDCWD, temp, int(d.Fd()), name, unix.RENAME_NOREPLACE); e != nil {
		return e
	}
	return d.Sync()
}
func currentSwapLoad(d *os.File, name string, key []byte, value any) error {
	if len(key) != 32 {
		return fmt.Errorf("invalid transaction key")
	}
	f, e := currentSwapOpen(d, name, unix.O_RDONLY|unix.O_NONBLOCK)
	if e != nil {
		return e
	}
	defer f.Close()
	s, e := currentSwapStat(f)
	if e != nil || s.Uid != 0 || s.Mode != unix.S_IFREG|0600 || s.Nlink != 1 || s.Size < 1 || s.Size > currentSwapMaxReceipt {
		return fmt.Errorf("unsafe receipt")
	}
	raw, e := io.ReadAll(io.LimitReader(f, currentSwapMaxReceipt+1))
	if e != nil || len(raw) > currentSwapMaxReceipt {
		return fmt.Errorf("receipt read failed")
	}
	var r currentSwapReceipt
	if e = json.Unmarshal(raw, &r); e != nil {
		return e
	}
	mac, e := hex.DecodeString(r.MAC)
	if e != nil || !hmac.Equal(mac, currentSwapMAC(key, name, r.Payload)) {
		return fmt.Errorf("receipt authentication failed")
	}
	return json.Unmarshal(r.Payload, value)
}
func currentSwapSamePlanIdentity(a, b currentSwapPlan) bool {
	return a.Version == b.Version && a.FSID == b.FSID && a.Live == b.Live && a.Work == b.Work && a.Stage == b.Stage && a.LostFound == b.LostFound
}
func currentSwapPinned(l currentSwapLayout, p currentSwapPlan) error {
	fresh, e := currentSwapOpenLayout(l.live)
	if e != nil {
		return e
	}
	defer fresh.close()
	id, e := currentSwapIdentity(fresh)
	if e != nil || !currentSwapSamePlanIdentity(id, p) || fresh.mount != l.mount {
		return fmt.Errorf("transaction identity changed")
	}
	return nil
}

// Keenetic can consume its install queue before invoking the boot script.
// Reject pending inputs on either side of the swap and reject unsafe aliases.
func currentSwapEmptyInstallQueues(l currentSwapLayout) error {
	for _, root := range []*os.File{l.live, l.stage} {
		dir, err := currentSwapDir(l, root, "install", false)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return fmt.Errorf("unsafe install queue: %w", err)
		}
		names, err := dir.Readdirnames(1)
		closeErr := dir.Close()
		if len(names) != 0 || !errors.Is(err, io.EOF) || closeErr != nil {
			return fmt.Errorf("install queue is not provably empty")
		}
	}
	return nil
}

// currentSwapPrepare must be called after stopping all writers. It records
// exact old/new inodes and refuses unexpected namespaces before any movement.
func currentSwapPrepare(live *os.File, key []byte) error {
	l, e := currentSwapOpenLayout(live)
	if e != nil {
		return e
	}
	defer l.close()
	if e = currentSwapEmptyInstallQueues(l); e != nil {
		return e
	}
	if e = unix.Flock(int(l.work.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return e
	}
	defer unix.Flock(int(l.work.Fd()), unix.LOCK_UN)
	p, e := currentSwapIdentity(l)
	if e != nil {
		return e
	}
	a, e := currentSwapScan(l)
	if e != nil {
		return e
	}
	for n, v := range a {
		// A native live-only runtime directory stays in place. Never skip an archived entry.
		if n == ".webdav-temp" && v.Stage == 0 {
			continue
		}
		p.Entries = append(p.Entries, currentSwapEntry{n, v.Live, v.Stage})
	}
	sort.Slice(p.Entries, func(i, j int) bool {
		a, b := p.Entries[i].Name, p.Entries[j].Name
		if a == "etc" {
			return false
		}
		if b == "etc" {
			return true
		}
		return a < b
	})
	// A boot anchor must be present on both sides. The orchestrator is also
	// responsible for validating the guard script and its original counterpart.
	if v, ok := a["etc"]; !ok || v.Live == 0 || v.Stage == 0 {
		return fmt.Errorf("missing boot-anchor directories")
	}
	if e = currentGuardBoth(l); e != nil {
		return e
	}
	if _, e = currentSwapValidate(p, a, false); e != nil {
		return e
	}
	if e = currentSwapPinned(l, p); e != nil {
		return e
	}
	return currentSwapSave(l.work, currentSwapPlanFile, key, p)
}

// currentSwapResume uses an atomic exchange when both names exist. Unlike two
// renames, the live boot anchor never disappears. No file is deleted. A
// rollback request is durable and irreversible for this transaction.
// afterMove is a private test/progress callback invoked after both fsyncs.
func currentSwapResume(ctx context.Context, live *os.File, key []byte, requestRollback bool, quiescent func(context.Context) error, afterMove func(string) error) error {
	if quiescent == nil {
		return fmt.Errorf("missing namespace quiescence check")
	}
	l, e := currentSwapOpenLayout(live)
	if e != nil {
		return e
	}
	defer l.close()
	if e = currentSwapEmptyInstallQueues(l); e != nil {
		return e
	}
	if e = unix.Flock(int(l.work.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return e
	}
	defer unix.Flock(int(l.work.Fd()), unix.LOCK_UN)
	var p currentSwapPlan
	if e = currentSwapLoad(l.work, currentSwapPlanFile, key, &p); e != nil {
		return e
	}
	if e = currentSwapPinned(l, p); e != nil {
		return e
	}
	a, e := currentSwapScan(l)
	if e != nil {
		return e
	}
	if e = currentGuardBoth(l); e != nil {
		return e
	}
	if _, e = currentSwapValidate(p, a, false); e != nil {
		return e
	}
	var reverse bool
	e = currentSwapLoad(l.work, currentSwapReverseFile, key, &reverse)
	if errors.Is(e, unix.ENOENT) {
		reverse = false
		if requestRollback {
			if e = currentSwapSave(l.work, currentSwapReverseFile, key, true); e != nil {
				return e
			}
			reverse = true
		}
	} else if e != nil || !reverse {
		return fmt.Errorf("invalid rollback receipt: %v", e)
	}
	for count := 0; count <= len(p.Entries); count++ {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = currentSwapPinned(l, p); e != nil {
			return e
		}
		if e = currentGuardBoth(l); e != nil {
			return e
		}
		a, e = currentSwapScan(l)
		if e != nil {
			return e
		}
		next, e := currentSwapValidate(p, a, reverse)
		if e != nil {
			return e
		}
		if next == nil {
			return nil
		}
		n := next.Name
		v := a[n]
		i, e := currentSwapInode(l, l.live, n)
		if e != nil || i != v.Live {
			return fmt.Errorf("live name changed: %q", n)
		}
		i, e = currentSwapInode(l, l.stage, n)
		if e != nil || i != v.Stage {
			return fmt.Errorf("staged name changed: %q", n)
		}
		if e = currentSwapEmptyInstallQueues(l); e != nil {
			return e
		}
		if e = quiescent(ctx); e != nil {
			return fmt.Errorf("quiescence before moving %q: %w", n, e)
		}
		switch {
		case v.Live != 0 && v.Stage != 0:
			e = unix.Renameat2(int(l.live.Fd()), n, int(l.stage.Fd()), n, unix.RENAME_EXCHANGE)
		case v.Live != 0:
			e = unix.Renameat2(int(l.live.Fd()), n, int(l.stage.Fd()), n, unix.RENAME_NOREPLACE)
		default:
			e = unix.Renameat2(int(l.stage.Fd()), n, int(l.live.Fd()), n, unix.RENAME_NOREPLACE)
		}
		if e != nil {
			return fmt.Errorf("atomic move %q: %w", n, e)
		}
		if e = errors.Join(l.live.Sync(), l.stage.Sync()); e != nil {
			return e
		}
		if afterMove != nil {
			if e = afterMove(n); e != nil {
				return e
			}
		}
	}
	return fmt.Errorf("transaction did not converge")
}

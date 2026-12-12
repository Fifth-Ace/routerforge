//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"

	"golang.org/x/sys/unix"
)

const currentContentReceipt = "guarded-content.json"

type currentContentEntry struct {
	Name        string
	Inode       uint64
	Fingerprint string
}
type currentContentPlan struct {
	Version       int
	Layout        currentSwapPlan
	ArchiveDigest string
	Entries       []currentContentEntry
}

// A fingerprint callback must bind metadata, type, content and inode. The
// production adapter uses the existing workerFingerprint (not a filename-only
// digest). Keeping per-top-level fingerprints lets verification survive
// interrupted exchanges without retaining the archive decryption key.
type currentContentFingerprint func(context.Context, *os.File, string) (uint64, string, error)

func currentContentSeal(ctx context.Context, l currentSwapLayout, key []byte, digest string, fp currentContentFingerprint) error {
	if fp == nil || !currentHexDigest(digest) {
		return fmt.Errorf("invalid content seal input")
	}
	p, e := currentSwapIdentity(l)
	if e != nil {
		return e
	}
	if e = currentGuardStage(l); e != nil {
		return e
	}
	names, e := currentSwapNames(l.stage)
	if e != nil {
		return e
	}
	sort.Strings(names)
	out := currentContentPlan{Version: 1, Layout: p, ArchiveDigest: digest}
	for _, n := range names {
		if n == "lost+found" {
			continue
		}
		if !currentSwapName(n) {
			return fmt.Errorf("unsafe staged name %q", n)
		}
		ino, hash, e := fp(ctx, l.stage, n)
		if e != nil {
			return e
		}
		check, e := currentSwapInode(l, l.stage, n)
		if e != nil || ino == 0 || check != ino || !currentHexDigest(hash) {
			return fmt.Errorf("invalid staged content %q", n)
		}
		out.Entries = append(out.Entries, currentContentEntry{n, ino, hash})
	}
	if len(out.Entries) == 0 {
		return fmt.Errorf("empty content seal")
	}
	if e = currentSwapPinned(l, p); e != nil {
		return e
	}
	return currentSwapSave(l.work, currentContentReceipt, key, out)
}

func currentHexDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func currentGuardStage(l currentSwapLayout) error {
	d, e := currentGuardDir(l, l.stage)
	if e != nil {
		return e
	}
	defer d.Close()
	armed, _, e := currentGuardState(l, d)
	if e != nil || !armed {
		return fmt.Errorf("staged boot anchor not armed: %v", e)
	}
	return nil
}

// Verify every new object on its current side. An authenticated namespace
// plan, if present, must contain precisely the sealed new entries. No staged
// entry may disappear, move to an unplanned side, or change content.
func currentContentVerify(ctx context.Context, l currentSwapLayout, key []byte, digest string, installed bool, fp currentContentFingerprint) error {
	if fp == nil {
		return fmt.Errorf("missing fingerprint contract")
	}
	var seal currentContentPlan
	if e := currentSwapLoad(l.work, currentContentReceipt, key, &seal); e != nil {
		return e
	}
	if seal.Version != 1 || seal.ArchiveDigest != digest || !currentHexDigest(digest) || len(seal.Entries) == 0 || len(seal.Entries) > currentSwapMaxNames {
		return fmt.Errorf("invalid content seal")
	}
	if e := currentSwapPinned(l, seal.Layout); e != nil {
		return e
	}
	a, e := currentSwapScan(l)
	if e != nil {
		return e
	}
	var plan currentSwapPlan
	e = currentSwapLoad(l.work, currentSwapPlanFile, key, &plan)
	planned := e == nil
	if e != nil && !errors.Is(e, unix.ENOENT) {
		return e
	}
	if planned {
		if !currentSwapSamePlanIdentity(plan, seal.Layout) {
			return fmt.Errorf("content and namespace identities differ")
		}
		if _, e = currentSwapValidate(plan, a, false); e != nil {
			return e
		}
	} else if installed {
		return fmt.Errorf("namespace plan missing")
	}
	seen := map[string]bool{}
	for _, v := range seal.Entries {
		if !currentSwapName(v.Name) || seen[v.Name] || v.Inode == 0 || !currentHexDigest(v.Fingerprint) {
			return fmt.Errorf("invalid content entry")
		}
		seen[v.Name] = true
		pos, ok := a[v.Name]
		if !ok {
			return fmt.Errorf("missing content %q", v.Name)
		}
		side := l.stage
		if planned {
			if pos.Live == v.Inode && pos.Stage != v.Inode {
				side = l.live
			} else if pos.Stage != v.Inode || pos.Live == v.Inode {
				return fmt.Errorf("invalid placement %q", v.Name)
			}
		} else if pos.Stage != v.Inode {
			return fmt.Errorf("unplanned placement %q", v.Name)
		}
		if installed && side != l.live {
			return fmt.Errorf("not installed %q", v.Name)
		}
		ino, hash, e := fp(ctx, side, v.Name)
		if e != nil || ino != v.Inode || hash != v.Fingerprint {
			return fmt.Errorf("content verification failed %q: %v", v.Name, e)
		}
	}
	if planned {
		for _, p := range plan.Entries {
			if p.New != 0 && !seen[p.Name] {
				return fmt.Errorf("unsealed new name %q", p.Name)
			}
			if p.New == 0 && seen[p.Name] {
				return fmt.Errorf("unexpected sealed name %q", p.Name)
			}
		}
	} else {
		for n, p := range a {
			if p.Stage != 0 && !seen[n] {
				return fmt.Errorf("unsealed stage entry %q", n)
			}
		}
	}
	return currentSwapPinned(l, seal.Layout)
}

// The codec intentionally omits volatile /opt/tmp. Recreate it in the staged
// tree before the namespace plan is sealed. A real archived tmp is never
// replaced; only an explicit omission may request this regeneration.
func currentStageTmp(l currentSwapLayout) error {
	if n, e := currentSwapInode(l, l.stage, "tmp"); e != nil {
		return e
	} else if n != 0 {
		return fmt.Errorf("omitted tmp already exists")
	}
	if e := unix.Mkdirat(int(l.stage.Fd()), "tmp", 0700); e != nil {
		return e
	}
	f, e := currentSwapDir(l, l.stage, "tmp", true)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = unix.Fchown(int(f.Fd()), 0, 0); e != nil {
		return e
	}
	if e = unix.Fchmod(int(f.Fd()), 01777); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	return l.stage.Sync()
}

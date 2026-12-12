//go:build linux

package universalbackup

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"golang.org/x/sys/unix"
)

const currentStageReceipt = "archive-ready.json"

type currentStagePlan struct {
	Version                    int
	ArchiveDigest, Fingerprint string
	Tree                       uint64
	Layout                     currentSwapPlan
}

// A current-volume stage is private and not executable by other users. Reuse
// the existing RFF parser, replacement metadata policy and verified extractor.
// This function does not stop or start services, arm the boot guard or apply
// anything to /opt. The caller must pin the live root and archive, provide an
// independent transaction key, and prevent backup jobs while staging.
func stageCurrentRFF(ctx context.Context, live, archive *os.File, recoveryKey string, journalKey []byte, stable func() error, progress fb.Progress) (FullResult, error) {
	var zero FullResult
	if os.Geteuid() != 0 || len(journalKey) != 32 || stable == nil || !(recoveryKey == "" || ValidKey(recoveryKey)) {
		return zero, ErrOffline
	}
	if e := stable(); e != nil {
		return zero, e
	}
	st, e := currentSwapStat(live)
	if e != nil {
		return zero, e
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || st.Mode&0022 != 0 {
		return zero, ErrOffline
	}
	mount, e := currentSwapMount(live)
	if e != nil {
		return zero, e
	}
	src, e := archive.Stat()
	if e != nil {
		return zero, e
	}
	if !src.Mode().IsRegular() || src.Size() <= 0 || src.Size() > MaxArchiveBytes {
		return zero, ErrOffline
	}
	b, e := fullBudget()
	if e != nil {
		return zero, e
	}
	policy := func(h *tar.Header) (bool, error) {
		if h.Name == "opt/"+currentSwapWork {
			// New captures explicitly omit the private transaction workspace.
			// Accept only the omission marker, never archived workspace data.
			if h.PAXRecords["RF.omit"] == "explicit" && h.Typeflag == tar.TypeReg && h.Size == 0 && h.Linkname == "" {
				return replacementEntry(h)
			}
			return false, fmt.Errorf("restore workspace in archive: %w", ErrOffline)
		}
		if strings.HasPrefix(h.Name, "opt/"+currentSwapWork+"/") {
			return false, fmt.Errorf("restore workspace in archive: %w", ErrOffline)
		}
		if (h.Name == "opt/install" && h.Typeflag != tar.TypeDir) || strings.HasPrefix(h.Name, "opt/install/") {
			return false, fmt.Errorf("nonempty or unsafe archived install queue: %w", ErrOffline)
		}
		// The startup peer is reserved for the transaction; an imported archive
		// must not provide a ready-made guard or peer.
		if h.Name == "opt/etc/init.d/"+currentGuardPeer {
			return false, ErrOffline
		}
		return replacementEntry(h)
	}
	scan := func(visit func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
		if e := stable(); e != nil {
			return zero, e
		}
		if _, e := archive.Seek(0, io.SeekStart); e != nil {
			return zero, e
		}
		r, e := inspectRFF(ctx, archive, recoveryKey, b, progress, visit)
		if e != nil {
			return zero, e
		}
		after, e := archive.Stat()
		if e != nil || !os.SameFile(src, after) || src.Size() != after.Size() || !src.ModTime().Equal(after.ModTime()) {
			return zero, ErrSource
		}
		return r, nil
	}
	var root, init, opkg, db, omitTmp bool
	expected, e := scan(func(h *tar.Header) (io.WriteCloser, error) {
		keep, e := policy(h)
		if e != nil {
			return nil, &offlinePathError{h.Name, e}
		}
		if !keep {
			if h.Name == "opt/tmp" && h.PAXRecords["RF.omit"] == "explicit" {
				omitTmp = true
			}
			return nil, nil
		}
		switch h.Name {
		case "opt":
			root = h.Typeflag == tar.TypeDir
		case "opt/etc/init.d/rc.unslung":
			init = h.Typeflag == tar.TypeReg && h.Uid == 0 && h.Mode&07022 == 0 && h.Mode&0100 != 0
		case "opt/bin/opkg":
			opkg = h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeLink || h.Typeflag == tar.TypeSymlink
		case "opt/lib/opkg/status":
			db = h.Typeflag == tar.TypeReg
		}
		return nil, nil
	})
	if e != nil {
		return zero, e
	}
	if !root || !init || !opkg || !db {
		return zero, fmt.Errorf("required Entware archive startup/package files missing: %w", ErrOffline)
	}
	var fs syscall.Statfs_t
	if e = syscall.Fstatfs(int(live.Fd()), &fs); e != nil {
		return zero, e
	}
	if fs.Bsize <= 0 || expected.Bytes < 0 || expected.Bytes > b.Bytes || expected.Entries < 1 || expected.Entries > b.Entries {
		return zero, ErrLimit
	}
	free, e := fullFree(live)
	if e != nil {
		return zero, e
	}
	required := expected.Bytes + int64(expected.Entries)*(2*int64(fs.Bsize)+4096) + fullReserve
	if e = checkOfflineSpace(required, expected.Entries, free, fs.Ffree); e != nil {
		return zero, e
	}
	if e = stable(); e != nil {
		return zero, e
	}
	if e = unix.Mkdirat(int(live.Fd()), currentSwapWork, 0700); e != nil {
		return zero, e
	}
	// Do not automatically delete a failed staging tree. It remains a root-only
	// incomplete transaction; the activation API must never accept it without
	// the authenticated archive-ready receipt. No live file has been replaced.
	work, e := offlineDirAt(live, currentSwapWork, mount, true)
	if e != nil {
		return zero, e
	}
	defer work.Close()
	if e = unix.Flock(int(work.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return zero, e
	}
	defer unix.Flock(int(work.Fd()), unix.LOCK_UN)
	wi, e := offlineIno(work)
	if e != nil {
		return zero, e
	}
	check := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := stable(); e != nil {
			return e
		}
		i, e := offlineLocate(live, currentSwapWork)
		if e != nil || i != wi {
			return ErrOffline
		}
		return nil
	}
	verifiedScan := func(v func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
		r, e := scan(func(h *tar.Header) (io.WriteCloser, error) {
			if e := check(); e != nil {
				return nil, e
			}
			return v(h)
		})
		if e == nil && r != expected {
			e = ErrRestorePlan
		}
		return r, e
	}
	if _, e = workerExtract(ctx, work, mount, check, verifiedScan, policy); e != nil {
		return zero, e
	}
	if e = workerCheckStaged(ctx, work, mount, verifiedScan, policy); e != nil {
		return zero, e
	}
	l, e := currentSwapOpenLayout(live)
	if e != nil {
		return zero, e
	}
	defer l.close()
	if omitTmp {
		if e = currentStageTmp(l); e != nil {
			return zero, e
		}
	}
	// Seal the actual prepared tree, including deliberately regenerated tmp,
	// only after the unmodified archived entries were read back above.
	tree, fingerprint, e := workerFingerprint(ctx, work, "opt", mount, b)
	if e != nil {
		return zero, e
	}
	p, e := currentSwapIdentity(l)
	if e != nil {
		return zero, e
	}
	if p.Stage != tree || p.Work != wi {
		return zero, ErrRestorePlan
	}
	// The archived init script must be an actual original, not a pre-armed guard.
	gd, e := currentGuardDir(l, l.stage)
	if e != nil {
		return zero, e
	}
	armed, peer, e := currentGuardState(l, gd)
	gd.Close()
	if e != nil || armed || peer {
		return zero, ErrOffline
	}
	if e = check(); e != nil {
		return zero, e
	}
	if e = currentSwapSave(work, currentStageReceipt, journalKey, currentStagePlan{1, expected.SHA256, fingerprint, tree, p}); e != nil {
		return zero, e
	}
	if e = errors.Join(work.Sync(), live.Sync()); e != nil {
		return zero, e
	}
	return expected, nil
}

// Prepare the guarded content seal from an authenticated ready receipt. Only
// the staged script is changed here. The live boot script is not armed by
// this function, and no archived executable is run.
func sealCurrentRFF(ctx context.Context, live *os.File, journalKey []byte) (currentStagePlan, error) {
	return sealCurrentRFFFrom(ctx, live, journalKey, currentStageReceipt)
}

func sealCurrentRFFFrom(ctx context.Context, live *os.File, journalKey []byte, receipt string) (currentStagePlan, error) {
	var ready currentStagePlan
	l, e := currentSwapOpenLayout(live)
	if e != nil {
		return ready, e
	}
	defer l.close()
	if e = unix.Flock(int(l.work.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return ready, e
	}
	defer unix.Flock(int(l.work.Fd()), unix.LOCK_UN)
	if e = currentSwapLoad(l.work, receipt, journalKey, &ready); e != nil {
		return ready, e
	}
	if ready.Version != 1 || !currentHexDigest(ready.ArchiveDigest) || !currentHexDigest(ready.Fingerprint) || ready.Tree != ready.Layout.Stage {
		return ready, ErrRestorePlan
	}
	if e = currentSwapPinned(l, ready.Layout); e != nil {
		return ready, e
	}
	b, e := fullBudget()
	if e != nil {
		return ready, e
	}
	fp := func(c context.Context, p *os.File, n string) (uint64, string, error) {
		return workerFingerprint(c, p, n, l.mount, b)
	}
	// A previously sealed stage can be resumed without changing the script.
	var existing currentContentPlan
	e = currentSwapLoad(l.work, currentContentReceipt, journalKey, &existing)
	if e == nil {
		return ready, currentContentVerify(ctx, l, journalKey, ready.ArchiveDigest, false, fp)
	}
	if !errors.Is(e, unix.ENOENT) {
		return ready, e
	}
	ino, digest, e := fp(ctx, l.work, "opt")
	if e != nil || ino != ready.Tree || digest != ready.Fingerprint {
		return ready, ErrRestorePlan
	}
	if e = currentGuardArm(l, l.stage); e != nil {
		return ready, e
	}
	return ready, currentContentSeal(ctx, l, journalKey, ready.ArchiveDigest, fp)
}

func verifyCurrentRFFContent(ctx context.Context, live *os.File, key []byte, digest string, installed bool) error {
	l, e := currentSwapOpenLayout(live)
	if e != nil {
		return e
	}
	defer l.close()
	b, e := fullBudget()
	if e != nil {
		return e
	}
	return currentContentVerify(ctx, l, key, digest, installed, func(c context.Context, p *os.File, n string) (uint64, string, error) {
		return workerFingerprint(c, p, n, l.mount, b)
	})
}

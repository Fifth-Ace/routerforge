package universalbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/sys/unix"
)

const currentWorkerFile = "worker"
const currentKeyFile = "journal.key"
const currentWorkerReceipt = "boot-worker.json"
const currentActivationReceipt = "activation-request.json"
const currentRootReceipt = "root-metadata.json"
const CurrentRestoreWorkerPath = "/opt/bin/routerforge-current-restore-worker"

type currentWorkerPlan struct {
	Version         int
	Worker, Archive string
}

type currentConfigOutput struct{ bytes.Buffer }

func (b *currentConfigOutput) Write(p []byte) (int, error) {
	if len(p) > (2<<20)-b.Len() {
		return 0, ErrLimit
	}
	return b.Buffer.Write(p)
}

func currentNativeContract(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd, err := safety.CommandContext(ctx, "/bin/ndmc", "-c", "show running-config")
	if err != nil {
		return fmt.Errorf("cannot create native OPKG configuration query: %w", err)
	}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/bin:/sbin:/usr/bin:/usr/sbin"}
	cmd.WaitDelay = 2 * time.Second
	var out currentConfigOutput
	cmd.Stdout = &out
	defer func() { clear(out.Bytes()) }()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cannot verify native OPKG configuration: %w", err)
	}
	return currentBootContract(&out)
}

func currentNativeVolume(live *os.File) error {
	st, err := currentSwapStat(live)
	if err != nil {
		return err
	}
	mt, err := currentSwapMount(live)
	if err != nil {
		return err
	}
	now, err := os.Open("/opt")
	if err != nil {
		return err
	}
	defer now.Close()
	ns, err := currentSwapStat(now)
	if err != nil || st.Dev != ns.Dev || st.Ino != ns.Ino {
		return ErrOffline
	}
	nm, err := currentSwapMount(now)
	if err != nil || nm != mt {
		return ErrOffline
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	defer f.Close()
	aliases, err := currentRestoreMountAliases(f, mt, currentDeviceString(uint64(st.Dev)))
	if err != nil {
		return err
	}
	for _, name := range aliases {
		if name == "/opt" {
			return nil
		}
	}
	return ErrOffline
}

func currentWorkerDigest(f *os.File, mode uint32) (string, error) {
	st, err := currentSwapStat(f)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&07777 != mode || st.Nlink != 1 || st.Size < 1 || st.Size > 64<<20 {
		return "", ErrOffline
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, st.Size+1))
	if err != nil || n != st.Size {
		return "", ErrOffline
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func currentPublishWorkerFile(work *os.File, name string, mode os.FileMode, source io.Reader) error {
	file, err := os.CreateTemp(fdPath(work), ".boot-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = file.Chmod(mode); err == nil {
		var n int64
		n, err = io.Copy(file, io.LimitReader(source, (64<<20)+1))
		if err == nil && n > 64<<20 {
			err = ErrLimit
		}
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err = os.Link(file.Name(), filepath.Join(fdPath(work), name)); err != nil {
		return err
	}
	if err = os.Remove(file.Name()); err != nil {
		return err
	}
	return work.Sync()
}

// PrepareCurrentRestore verifies the RFF and publishes the boot worker before
// any caller may request activation. A failed stage remains private.
func PrepareCurrentRestore(ctx context.Context, archive *os.File, recoveryKey, expected, version string, progress fb.Progress) (FullResult, error) {
	var zero FullResult
	if os.Geteuid() != 0 {
		return zero, ErrOffline
	}
	if err := currentNativeContract(ctx); err != nil {
		return zero, err
	}
	live, err := os.Open("/opt")
	if err != nil {
		return zero, err
	}
	defer live.Close()
	if !currentHexDigest(expected) {
		return zero, ErrRestorePlan
	}
	oldRoot, err := currentReadRoot(live)
	if err != nil {
		return zero, err
	}
	var newRoot currentRootMetadata

	src, err := os.OpenFile(CurrentRestoreWorkerPath, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return zero, err
	}
	defer src.Close()
	hash, err := currentWorkerDigest(src, 0755)
	if err != nil {
		return zero, err
	}
	if _, err = src.Seek(0, io.SeekStart); err != nil {
		return zero, err
	}
	var key [32]byte
	if _, err = rand.Read(key[:]); err != nil {
		return zero, err
	}
	defer clear(key[:])
	result, err := stageCurrentRFFWithRoot(ctx, live, archive, recoveryKey, key[:], func() error { return currentNativeVolume(live) }, progress, func(h *tar.Header) error {
		attrs, err := workerAttributes(h)
		if err != nil {
			return err
		}
		newRoot = currentRootMetadata{uint32(h.Uid), uint32(h.Gid), uint32(h.Mode), h.ModTime.UnixNano(), attrs}
		return nil
	})
	if err != nil {
		return zero, err
	}
	if result.SHA256 != expected {
		return zero, ErrRestorePlan
	}

	l, err := currentSwapOpenLayout(live)
	if err != nil {
		return zero, err
	}
	defer l.close()
	if err = currentSwapEmptyInstallQueues(l); err != nil {
		return zero, err
	}

	if err = currentPublishWorkerFile(l.work, currentWorkerFile, 0700, src); err != nil {
		return zero, err
	}
	f, err := currentSwapOpen(l.work, currentWorkerFile, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return zero, err
	}
	actual, err := currentWorkerDigest(f, 0700)
	f.Close()
	if err != nil || actual != hash {
		return zero, ErrRestorePlan
	}
	if err = currentPublishWorkerFile(l.work, currentKeyFile, 0600, bytes.NewReader(key[:])); err != nil {
		return zero, err
	}
	if err = currentPrepareControlPackages(ctx, l, key[:], expected, version, src); err != nil {
		return zero, err
	}
	if _, err = sealCurrentRFFFrom(ctx, live, key[:], currentControlReadyReceipt); err != nil {
		return zero, err
	}

	if err = currentSwapSave(l.work, currentRootReceipt, key[:], [2]currentRootMetadata{oldRoot, newRoot}); err != nil {
		return zero, err
	}
	if err = currentSwapSave(l.work, currentWorkerReceipt, key[:], currentWorkerPlan{1, hash, result.SHA256}); err != nil {
		return zero, err
	}
	return result, nil
}

func currentWorkerCredentials(l currentSwapLayout) ([]byte, currentWorkerPlan, error) {
	var plan currentWorkerPlan
	f, err := privateFile(l.work, currentKeyFile)
	if err != nil {
		return nil, plan, err
	}
	defer f.Close()
	key, err := io.ReadAll(io.LimitReader(f, 33))
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, plan, ErrOffline
	}
	err = currentSwapLoad(l.work, currentWorkerReceipt, key, &plan)
	// The key is created before package preparation; the authenticated worker
	// receipt is published only after the stage is complete. Preserve absence
	// so status can distinguish incomplete preparation from a corrupt receipt.
	if errors.Is(err, unix.ENOENT) {
		clear(key)
		return nil, plan, err
	}
	if err != nil || plan.Version != 1 || !currentHexDigest(plan.Worker) || !currentHexDigest(plan.Archive) {
		clear(key)
		return nil, plan, ErrRestorePlan
	}
	return key, plan, nil
}

func currentHTTPHealth(ctx context.Context, address, socket string) error {
	transport := &http.Transport{DisableKeepAlives: true}
	if socket != "" {
		transport.DialContext = func(c context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(c, "unix", socket)
		}
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var health struct{ OK bool }
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&health) != nil || !health.OK {
		return fmt.Errorf("service health probe did not return success")
	}
	return nil
}

// RunCurrentRestoreBoot is used only by the separately built boot worker.
func RunCurrentRestoreBoot(ctx context.Context, action, caller string) (resultErr error) {
	if os.Geteuid() != 0 || (action != "start" && action != "stop" && action != "activate") || len(caller) > 128 || strings.ContainsAny(caller, "\x00\r\n") {
		return ErrOffline
	}
	// Admission has already checked the native initrc. Avoid an NDM RPC
	// from inside the initrc callback, which may be waiting on this process.
	live, err := os.Open("/opt")
	if err != nil {
		return err
	}
	defer live.Close()
	if err = currentNativeVolume(live); err != nil {
		return err
	}
	l, err := currentSwapOpenLayout(live)
	if err != nil {
		return err
	}
	defer l.close()
	lock, err := currentActivationLock(l, action == "activate")
	if err != nil {
		return err
	}
	defer lock.Close()

	key, plan, err := currentWorkerCredentials(l)
	if err != nil {
		return err
	}
	defer clear(key)
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, currentRecordActivationDiagnostic(l.work, key, action, resultErr))
		}
	}()

	worker, err := currentSwapOpen(l.work, currentWorkerFile, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	workerHash, err := currentWorkerDigest(worker, 0700)
	worker.Close()
	if err != nil || workerHash != plan.Worker {
		return ErrRestorePlan
	}

	self, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	hash, err := currentWorkerDigest(self, 0700)
	self.Close()
	if err != nil || hash != plan.Worker {
		return ErrRestorePlan
	}

	var intent string
	if err = currentSwapLoad(l.work, currentActivationReceipt, key, &intent); err != nil || intent != plan.Archive {
		return ErrRestorePlan
	}
	var roots [2]currentRootMetadata
	if err = currentSwapLoad(l.work, currentRootReceipt, key, &roots); err != nil {
		return err
	}
	activate := action == "activate"
	needsRestart := action == "start"
	var warnings []error
	inventory := func(root *os.File) ([]currentServiceSpec, error) {
		scripts, skipped, err := currentServiceInventoryForRestore(l, root)
		warnings = append(warnings, skipped...)
		return scripts, err
	}
	verifyStopped := func(ctx context.Context, scripts []currentServiceSpec, quiescent func(context.Context) error) error {
		stopErr := currentStopServices(ctx, scripts, caller)
		if err := currentWaitQuiescent(ctx, quiescent); err != nil {
			return errors.Join(stopErr, err)
		}
		if stopErr != nil {
			warnings = append(warnings, stopErr)
		}
		return nil
	}
	if action != "stop" {
		defer func() {
			if resultErr == nil {
				return
			}
			// A failed activation before the namespace plan must not strand the
			// original system behind the guard. Only an authenticated original placement is safe.
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
			defer cancel()
			abortErr := currentNativeVolume(live)
			if abortErr == nil {
				abortErr = currentAbortBeforeSwitch(l, key, needsRestart, func() (bool, error) {
					if err := currentNativeVolume(live); err != nil {
						return false, err
					}
					scripts, err := inventory(live)
					if err != nil {
						return false, err
					}
					started, err := currentStartServices(cleanupCtx, scripts, caller)
					if err != nil {
						return false, err
					}
					return currentServiceHealth(cleanupCtx, scripts, started, caller)
				})
			}
			journalErr := currentRecordActivationFailure(l.work, key)
			resultErr = errors.Join(resultErr, abortErr, journalErr)
		}()
	}
	if activate {
		if err = currentNativeContract(ctx); err != nil {
			return err
		}
		if err = currentSwapEmptyInstallQueues(l); err != nil {
			return err
		}
		if err = currentGuardArm(l, live); err != nil {
			return err
		}
	}
	guardDir, err := currentGuardDir(l, live)
	if err != nil {
		return err
	}
	armed, _, err := currentGuardState(l, guardDir)
	guardDir.Close()
	if err != nil || !armed {
		return ErrRestorePlan
	}

	quiescent := func(c context.Context) error {
		if e := c.Err(); e != nil {
			return e
		}
		if e := currentNativeVolume(live); e != nil {
			return e
		}
		return currentProcQuiescent("/proc", os.Getpid(), l.dev)
	}
	if action == "stop" {
		if err = unix.Flock(int(live.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			return err
		}
		defer unix.Flock(int(live.Fd()), unix.LOCK_UN)
		err = quiescent(ctx)
		if err == nil {
			return nil
		}
		if !errors.Is(err, errCurrentVolumeInUse) {
			return err
		}
		var plan currentSwapPlan
		err = currentSwapLoad(l.work, currentSwapPlanFile, key, &plan)
		if err == nil {
			// A partial exchange can pair the old startup script with new
			// binaries. Neither side is safe to invoke in that state.
			if currentBootCheckPlacement(l, key, false) != nil && currentBootCheckPlacement(l, key, true) != nil {
				return ErrRestorePlan
			}
		} else if !errors.Is(err, unix.ENOENT) {
			return err
		}
		scripts, err := inventory(live)
		if err != nil {
			return err
		}
		return verifyStopped(ctx, scripts, quiescent)
	}

	if activate {
		scripts, err := inventory(live)
		if err != nil {
			return err
		}
		needsRestart = true
		if err = verifyStopped(ctx, scripts, quiescent); err != nil {
			return err
		}
	}
	var prior currentBootOutcome
	priorErr := currentSwapLoad(l.work, currentBootOutcomeFile, key, &prior)
	if priorErr != nil && !errors.Is(priorErr, unix.ENOENT) {
		return priorErr
	}
	var started map[string]bool
	var runningScripts []currentServiceSpec
	unverified := false
	_, err = currentBootConverge(ctx, live, key, currentBootHooks{
		quiescent:       quiescent,
		verifyPrepared:  func(c context.Context) error { return verifyCurrentRFFContent(c, live, key, plan.Archive, false) },
		verifyInstalled: func(c context.Context) error { return verifyCurrentRFFContent(c, live, key, plan.Archive, true) },
		start: func(c context.Context, restored bool) error {
			if priorErr != nil {
				root := roots[0]
				if restored {
					root = roots[1]
				}
				if err := currentNativeVolume(live); err != nil {
					return err
				}
				if err := currentApplyRoot(live, root); err != nil {
					return err
				}
			}
			scripts, err := inventory(l.live)
			if err != nil {
				return err
			}
			runningScripts = scripts
			started, err = currentStartServices(c, scripts, caller)
			for _, spec := range scripts {
				if ok, attempted := started[spec.Name]; attempted && !ok && !currentServiceRequired(spec.Name) {
					warnings = append(warnings, fmt.Errorf("optional service did not start: %s", spec.Name))
				}
			}
			return err
		},
		stop: func(c context.Context) error {
			c, cancel := context.WithTimeout(context.WithoutCancel(c), 2*time.Minute)
			defer cancel()
			scripts, err := inventory(l.live)
			if err != nil {
				return err
			}
			return verifyStopped(c, scripts, quiescent)
		},
		health: func(c context.Context, _ bool) error {
			var err error
			unverified, err = currentServiceHealth(c, runningScripts, started, caller)
			return err
		},
		unverified: func() bool { return unverified },
		warnings:   func() error { return errors.Join(warnings...) },
	})
	return err
}

// CurrentRestoreStatus reads the authenticated transaction status from disk.
// Missing credentials can describe a failed preparation, but only the absence
// of an activation intent, mutation receipts and an armed guard permits discard.
func currentIncompleteRestoreStatus(l currentSwapLayout) (string, error) {
	if err := currentNoNamespaceMutation(l); err != nil {
		return "recovery_required", nil
	}
	for _, name := range []string{currentActivationReceipt, currentActivationFailureFile} {
		ino, err := currentSwapInode(l, l.work, name)
		if err != nil || ino != 0 {
			return "recovery_required", nil
		}
	}
	armed, peer, err := currentLiveGuard(l)
	if err != nil || armed || peer {
		return "recovery_required", nil
	}
	return "incomplete", nil
}

func CurrentRestoreStatus() (string, error) {
	live, err := os.Open("/opt")
	if err != nil {
		return "", err
	}
	defer live.Close()
	return currentRestoreStatusAt(live)
}

func currentRestoreStatusAt(live *os.File) (string, error) {
	l, err := currentSwapOpenLayout(live)
	if errors.Is(err, unix.ENOENT) {
		work, err := currentSwapOpen(live, currentSwapWork, unix.O_PATH)
		if errors.Is(err, unix.ENOENT) {
			return "idle", nil
		}
		if err != nil {
			return "", err
		}
		work.Close()
		return "incomplete", nil
	}
	if err != nil {
		return "", err
	}
	defer l.close()
	key, _, err := currentWorkerCredentials(l)
	if errors.Is(err, unix.ENOENT) {
		return currentIncompleteRestoreStatus(l)
	}
	if err != nil {
		return "", err
	}
	defer clear(key)
	var outcome currentBootOutcome
	err = currentSwapLoad(l.work, currentBootOutcomeFile, key, &outcome)
	if err == nil {
		if outcome.Version != 1 {
			return "", ErrRestorePlan
		}
		armed, peer, e := currentLiveGuard(l)
		if e != nil || armed || peer {
			return "recovery_required", nil
		}
		if outcome.Restored {
			if outcome.Unverified {
				return "restored_unverified", nil
			}
			return "restored", nil
		}
		if outcome.Unverified {
			return "rolled_back_unverified", nil
		}
		return "rolled_back", nil
	}
	if !errors.Is(err, unix.ENOENT) {
		return "", err
	}
	failed, err := currentActivationFailed(l.work, key)
	if err != nil {
		return "", err
	}
	if failed {
		if currentCanDiscardFailed(l, key) == nil {
			return "activation_failed", nil
		}
		return "recovery_required", nil
	}
	var plan currentSwapPlan
	err = currentSwapLoad(l.work, currentSwapPlanFile, key, &plan)
	if err == nil {
		return "switching", nil
	}
	if !errors.Is(err, unix.ENOENT) {
		return "", err
	}
	var intent string
	err = currentSwapLoad(l.work, currentActivationReceipt, key, &intent)
	if err == nil {
		return "activation_pending", nil
	}
	if !errors.Is(err, unix.ENOENT) {
		return "", err
	}
	return "prepared", nil
}

// CancelCurrentRestore discards only an unarmed, pre-switch transaction.
func CancelCurrentRestore() error { return currentDiscard(false) }

// ForgetCurrentRestore removes the inactive tree after a durable outcome.
func ForgetCurrentRestore() error { return currentDiscard(true) }

func currentDiscard(completed bool) error {
	live, err := os.Open("/opt")
	if err != nil {
		return err
	}
	defer live.Close()
	if err = currentNativeVolume(live); err != nil {
		return err
	}
	if err = unix.Flock(int(live.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	defer unix.Flock(int(live.Fd()), unix.LOCK_UN)
	st, err := currentSwapStat(live)
	if err != nil {
		return err
	}
	mt, err := currentSwapMount(live)
	if err != nil {
		return err
	}
	l := currentSwapLayout{live: live, dev: uint64(st.Dev), mount: mt}
	l.work, err = currentSwapDir(l, live, currentSwapWork, true)
	if err != nil {
		return err
	}
	defer l.work.Close()
	if err = unix.Flock(int(l.work.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	defer unix.Flock(int(l.work.Fd()), unix.LOCK_UN)
	activationLock, err := currentActivationLock(l, false)
	if err != nil {
		return err
	}
	defer activationLock.Close()
	if completed {
		layout, err := currentSwapOpenLayout(live)
		if err != nil {
			return err
		}
		defer layout.close()
		key, _, err := currentWorkerCredentials(layout)
		if err != nil {
			return err
		}
		defer clear(key)
		var outcome currentBootOutcome
		if err = currentSwapLoad(layout.work, currentBootOutcomeFile, key, &outcome); err != nil || outcome.Version != 1 {
			return ErrRestorePlan
		}
		if err = currentBootCheckCompletedPlacement(layout, key, !outcome.Restored); err != nil {
			return err
		}
	} else {
		// An authenticated, terminal pre-switch failure is discardable only
		// when the boot guard has been released and no namespace plan exists.
		intent, err := currentSwapInode(l, l.work, currentActivationReceipt)
		if err != nil {
			return err
		}
		if intent != 0 {
			layout, err := currentSwapOpenLayout(live)
			if err != nil {
				return err
			}
			defer layout.close()
			key, _, err := currentWorkerCredentials(layout)
			if err != nil {
				return err
			}
			defer clear(key)
			if err = currentCanDiscardFailed(layout, key); err != nil {
				return err
			}
		}
		for _, name := range []string{currentSwapPlanFile, currentSwapReverseFile, currentBootAttemptFile, currentBootOutcomeFile} {
			inode, err := currentSwapInode(l, l.work, name)
			if err != nil || inode != 0 {
				return ErrRestorePlan
			}
		}
	}
	dir, err := currentGuardDir(l, live)
	if err != nil {
		return err
	}
	armed, peer, err := currentGuardState(l, dir)
	dir.Close()
	if err != nil || armed || peer {
		return ErrRestorePlan
	}
	wi, err := currentSwapStat(l.work)
	if err != nil {
		return err
	}
	ino, err := currentSwapInode(l, live, currentSwapWork)
	if err != nil || ino != wi.Ino {
		return ErrRestorePlan
	}
	if err = currentNativeVolume(live); err != nil {
		return err
	}
	if err = os.RemoveAll(filepath.Join(fdPath(live), currentSwapWork)); err != nil {
		return err
	}
	return live.Sync()
}

type currentRootMetadata struct {
	UID, GID, Mode uint32
	Mtime          int64
	Attrs          map[string][]byte
}

func currentReadRoot(live *os.File) (currentRootMetadata, error) {
	st, err := currentSwapStat(live)
	if err != nil {
		return currentRootMetadata{}, err
	}
	attrs, err := workerReadAttrs(fdPath(live), false)
	return currentRootMetadata{st.Uid, st.Gid, st.Mode & 07777, st.Mtim.Nano(), attrs}, err
}

func currentApplyRoot(live *os.File, want currentRootMetadata) error {
	if want.UID != 0 || want.Mode&07022 != 0 {
		return ErrOffline
	}
	got, err := currentReadRoot(live)
	if err != nil {
		return err
	}
	if err = unix.Fchown(int(live.Fd()), int(want.UID), int(want.GID)); err != nil {
		return err
	}
	if err = unix.Fchmod(int(live.Fd()), want.Mode); err != nil {
		return err
	}
	for name := range got.Attrs {
		if _, ok := want.Attrs[name]; !ok {
			if err = unix.Fremovexattr(int(live.Fd()), name); err != nil && !errors.Is(err, unix.ENODATA) {
				return err
			}
		}
	}
	for name, value := range want.Attrs {
		if err = unix.Fsetxattr(int(live.Fd()), name, value, 0); err != nil {
			return err
		}
	}
	if err = unix.UtimesNanoAt(unix.AT_FDCWD, fdPath(live), []unix.Timespec{
		{Nsec: unix.UTIME_OMIT}, unix.NsecToTimespec(want.Mtime),
	}, 0); err != nil {
		return err
	}
	got, err = currentReadRoot(live)
	if err != nil || got.UID != want.UID || got.GID != want.GID || got.Mode != want.Mode || got.Mtime != want.Mtime || len(got.Attrs) != len(want.Attrs) {
		return ErrRestorePlan
	}
	for name, value := range want.Attrs {
		if actual, ok := got.Attrs[name]; !ok || !bytes.Equal(actual, value) {
			return ErrRestorePlan
		}
	}
	return live.Sync()
}

// LaunchCurrentRestore starts the pinned worker without retaining the HTTP
// request, its signals, or any of its standard descriptors.
func LaunchCurrentRestore(ctx context.Context) error {
	if err := currentNativeContract(ctx); err != nil {
		return err
	}
	live, err := os.Open("/opt")
	if err != nil {
		return err
	}
	defer live.Close()
	if err = currentNativeVolume(live); err != nil {
		return err
	}
	l, err := currentSwapOpenLayout(live)
	if err != nil {
		return err
	}
	defer l.close()
	if err = unix.Flock(int(l.work.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	defer unix.Flock(int(l.work.Fd()), unix.LOCK_UN)
	activationLock, err := currentActivationLock(l, false)
	if err != nil {
		return err
	}
	defer activationLock.Close()
	key, plan, err := currentWorkerCredentials(l)
	if err != nil {
		return err
	}
	defer clear(key)
	var ready currentStagePlan
	if err = currentSwapLoad(l.work, currentControlReadyReceipt, key, &ready); err != nil || ready.ArchiveDigest != plan.Archive {
		return ErrRestorePlan
	}
	if err = currentSwapPinned(l, ready.Layout); err != nil {
		return err
	}
	if err = currentSwapEmptyInstallQueues(l); err != nil {
		return err
	}
	failed, err := currentActivationFailed(l.work, key)
	if err != nil || failed {
		return ErrRestorePlan
	}
	var intent string
	err = currentSwapLoad(l.work, currentActivationReceipt, key, &intent)
	if errors.Is(err, unix.ENOENT) {
		if err = currentSwapSave(l.work, currentActivationReceipt, key, plan.Archive); err != nil {
			return err
		}
	} else if err != nil || intent != plan.Archive {
		return ErrRestorePlan
	} else {
		// The inherited activation lock already rules out a running worker.
		// Only an unchanged, unarmed transaction may retry this intent.
		armed, peer, err := currentLiveGuard(l)
		if err != nil {
			return err
		}
		if armed || peer {
			return fmt.Errorf("restore startup guard already engaged: %w", ErrRestorePlan)
		}
	}
	if inode, err := currentSwapInode(l, l.work, currentSwapPlanFile); err != nil || inode != 0 {
		return ErrRestorePlan
	}
	bin, err := currentSwapOpen(l.work, currentWorkerFile, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer bin.Close()
	hash, err := currentWorkerDigest(bin, 0700)
	if err != nil || hash != plan.Worker {
		return ErrRestorePlan
	}
	cmd := exec.Command("/proc/self/fd/3", "--current-restore-boot", "activate", "RouterForge")
	cmd.ExtraFiles = []*os.File{bin, activationLock}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/bin:/sbin:/usr/bin:/usr/sbin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return errors.Join(err, currentRecordActivationFailure(l.work, key), currentRecordActivationDiagnostic(l.work, key, "launch", err))
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			// The worker itself records errors after admission. This fallback
			// covers an early exit while the launching Admin is still alive.
			currentRecordWorkerExit(plan, ready.Layout)
		}
	}()
	return nil
}

//go:build linux

package universalbackup

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const currentActivationFailureFile = "activation-failed.json"

func currentLiveGuard(l currentSwapLayout) (bool, bool, error) {
	d, err := currentGuardDir(l, l.live)
	if err != nil {
		return false, false, err
	}
	defer d.Close()
	return currentGuardState(l, d)
}
func currentActivationFailed(work *os.File, key []byte) (bool, error) {
	var failed bool
	err := currentSwapLoad(work, currentActivationFailureFile, key, &failed)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !failed {
		return false, ErrRestorePlan
	}
	return true, nil
}
func currentRecordActivationFailure(work *os.File, key []byte) error {
	failed, err := currentActivationFailed(work, key)
	if err != nil || failed {
		return err
	}
	err = currentSwapSave(work, currentActivationFailureFile, key, true)
	if errors.Is(err, unix.EEXIST) {
		_, err = currentActivationFailed(work, key)
	}
	return err
}

// Keep the legacy failure marker for status and persist the first actual cause
// beside it. Both records use the existing private transaction journal.
func currentRecordActivationDiagnostic(work *os.File, key []byte, action string, cause error) error {
	record := struct {
		Action string
		Reason string
	}{action, cause.Error()}
	if len(record.Reason) > 4096 {
		record.Reason = record.Reason[:4096]
	}
	err := currentSwapSave(work, "activation-diagnostic.json", key, record)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}
	return err
}

func currentNoNamespaceMutation(l currentSwapLayout) error {
	for _, name := range []string{currentSwapPlanFile, currentSwapReverseFile, currentBootAttemptFile, currentBootOutcomeFile} {
		ino, err := currentSwapInode(l, l.work, name)
		if err != nil {
			return err
		}
		if ino != 0 {
			return ErrRestorePlan
		}
	}
	return nil
}

// No rollback guessing: only the absence of all namespace receipts permits
// restarting the unchanged tree. Keep the guard armed if restart fails.
func currentAbortBeforeSwitch(l currentSwapLayout, key []byte, needsRestart bool, restart func() (bool, error)) error {
	// A published plan is also safe to abort before its first move, but only
	// if every entry is still in the authenticated original position and no
	// attempt to run the new tree or reverse transaction has been recorded.
	for _, name := range []string{currentSwapReverseFile, currentBootAttemptFile, currentBootOutcomeFile} {
		ino, err := currentSwapInode(l, l.work, name)
		if err != nil {
			return err
		}
		if ino != 0 {
			return ErrRestorePlan
		}
	}
	var ready currentStagePlan
	if err := currentSwapLoad(l.work, currentControlReadyReceipt, key, &ready); err != nil {
		return err
	}
	if err := currentSwapPinned(l, ready.Layout); err != nil {
		return err
	}
	planned, err := currentSwapInode(l, l.work, currentSwapPlanFile)
	if err != nil {
		return err
	}
	if planned != 0 && currentBootCheckPlacement(l, key, true) != nil {
		return ErrRestorePlan
	}
	armed, peer, err := currentLiveGuard(l)
	if err != nil {
		return err
	}
	unverified := false
	if needsRestart {
		if !armed || restart == nil {
			return ErrRestorePlan
		}
		unverified, err = restart()
		if err != nil {
			return err
		}
	}
	if planned != 0 {
		if !needsRestart {
			return ErrRestorePlan
		}
		if err = currentSwapSave(l.work, currentBootOutcomeFile, key, currentBootOutcome{Version: 1, Restored: false, Unverified: unverified}); err != nil {
			return err
		}
	}
	if armed || peer {
		return currentGuardDisarm(l, l.live)
	}
	return nil
}

func currentCanDiscardFailed(l currentSwapLayout, key []byte) error {
	failed, err := currentActivationFailed(l.work, key)
	if err != nil {
		return err
	}
	if !failed {
		return ErrRestorePlan
	}
	if err = currentNoNamespaceMutation(l); err != nil {
		return err
	}
	armed, peer, err := currentLiveGuard(l)
	if err != nil || armed || peer {
		return ErrRestorePlan
	}
	return nil
}

// Launch holds the open-file-description lock before spawning; the same
// descriptor (fd 4) is inherited by the worker. There is no unlocked gap
// between dispatch and admission, and parent exit cannot release the child lock.
func currentActivationLock(l currentSwapLayout, inherited bool) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(fdPath(l.work), "activation.lock"), os.O_CREATE|unix.O_NOFOLLOW|os.O_RDWR|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	st, err := currentSwapStat(f)
	mount, me := currentSwapMount(f)
	if err != nil || me != nil || mount != l.mount || uint64(st.Dev) != l.dev || st.Mode != unix.S_IFREG|0600 || st.Uid != 0 || st.Nlink != 1 {
		f.Close()
		return nil, ErrOffline
	}
	if inherited {
		child := os.NewFile(4, "inherited activation lock")
		if child == nil {
			f.Close()
			return nil, ErrOffline
		}
		unix.CloseOnExec(4)
		other, e := currentSwapStat(child)
		f.Close()
		if e != nil || other.Dev != st.Dev || other.Ino != st.Ino {
			child.Close()
			return nil, ErrOffline
		}
		f = child
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func currentRecordWorkerExit(plan currentWorkerPlan, identity currentSwapPlan) {
	live, err := os.Open("/opt")
	if err != nil {
		return
	}
	defer live.Close()
	if currentNativeVolume(live) != nil {
		return
	}
	l, err := currentSwapOpenLayout(live)
	if err != nil {
		return
	}
	defer l.close()
	lock, err := currentActivationLock(l, false)
	if err != nil {
		return
	}
	defer lock.Close()
	if currentSwapPinned(l, identity) != nil {
		return
	}
	key, now, err := currentWorkerCredentials(l)
	if err != nil {
		return
	}
	defer clear(key)
	if now != plan {
		return
	}
	var outcome currentBootOutcome
	if err = currentSwapLoad(l.work, currentBootOutcomeFile, key, &outcome); !errors.Is(err, unix.ENOENT) {
		return
	}
	_ = currentRecordActivationFailure(l.work, key)
}

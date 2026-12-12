//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const currentBootAttemptFile = "activation-attempt.json"
const currentBootOutcomeFile = "activation-outcome.json"

type currentBootOutcome struct {
	Version    int
	Restored   bool
	Unverified bool   `json:",omitempty"`
	Reason     string `json:",omitempty"`
}

// The caller must implement these hooks using the native, independent boot
// environment. The coordinator never invokes a shell or starts an executable
// from an unverified archive. Hooks are deliberately private, not an API.
// verifyPrepared and verifyInstalled must validate content as well as identity;
// quiescent must reject all external writers, including nested mounts.
// start and stop act only on the current Entware tree, not KeeneticOS.
// start must be idempotent when called after a durable outcome on a new boot.
type currentBootHooks struct {
	quiescent       func(context.Context) error
	verifyPrepared  func(context.Context) error
	verifyInstalled func(context.Context) error
	start           func(context.Context, bool) error
	stop            func(context.Context) error
	health          func(context.Context, bool) error
	unverified      func() bool
	warnings        func() error
}

// currentBootConverge is called by an independent, single-instance boot worker,
// never by the live HTTP server. The durable attempt is created BEFORE starting
// restored services. An interrupted startup resumes the installed tree. A
// startup or health failure is recorded separately from data restoration;
// it must not discard an otherwise verified replacement.
func currentBootConverge(ctx context.Context, live *os.File, key []byte, h currentBootHooks) (currentBootOutcome, error) {
	var zero currentBootOutcome
	if len(key) != 32 || h.quiescent == nil || h.verifyPrepared == nil || h.verifyInstalled == nil || h.start == nil || h.health == nil {
		return zero, fmt.Errorf("incomplete independent boot contract")
	}
	if err := unix.Flock(int(live.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return zero, err
	}
	defer unix.Flock(int(live.Fd()), unix.LOCK_UN)
	l, err := currentSwapOpenLayout(live)
	if err != nil {
		return zero, err
	}
	defer l.close()
	var outcome currentBootOutcome
	err = currentSwapLoad(l.work, currentBootOutcomeFile, key, &outcome)
	if err == nil {
		if outcome.Version != 1 {
			return zero, fmt.Errorf("invalid activation outcome")
		}
		// No movement after a durable outcome, even if subsequent boot fails.
		if err = currentBootCheckCompletedPlacement(l, key, !outcome.Restored); err != nil {
			return zero, err
		}
		startErr := h.start(ctx, outcome.Restored)
		if startErr == nil {
			startErr = h.health(ctx, outcome.Restored)
		}
		return outcome, errors.Join(startErr, currentGuardDisarm(l, l.live))
	}
	if !errors.Is(err, unix.ENOENT) {
		return zero, err
	}
	if err = h.quiescent(ctx); err != nil {
		return zero, fmt.Errorf("quiescence: %w", err)
	}
	var plan currentSwapPlan
	err = currentSwapLoad(l.work, currentSwapPlanFile, key, &plan)
	newPlan := errors.Is(err, unix.ENOENT)
	if newPlan {
		if err = h.verifyPrepared(ctx); err != nil {
			return zero, fmt.Errorf("verify prepared tree: %w", err)
		}
		if err = currentSwapPrepare(live, key); err != nil {
			return zero, err
		}
	} else if err != nil {
		return zero, err
	}
	var attempt bool
	err = currentSwapLoad(l.work, currentBootAttemptFile, key, &attempt)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return zero, err
	}
	if err == nil && !attempt {
		return zero, fmt.Errorf("invalid activation attempt")
	}
	var reverse bool
	err = currentSwapLoad(l.work, currentSwapReverseFile, key, &reverse)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return zero, err
	}
	if err == nil && !reverse {
		return zero, fmt.Errorf("invalid rollback receipt")
	}
	rollback := func(reason error) (currentBootOutcome, error) {
		// The caller must prove writers are absent before every direction change.
		if e := h.quiescent(ctx); e != nil {
			return zero, e
		}
		if e := currentSwapResume(ctx, live, key, true, h.quiescent, nil); e != nil {
			return zero, e
		}
		if e := currentBootCheckPlacement(l, key, true); e != nil {
			return zero, e
		}
		result := currentBootStartupOutcome(ctx, false, h, reason)
		if e := currentSwapSave(l.work, currentBootOutcomeFile, key, result); e != nil {
			return zero, e
		}
		return result, currentGuardDisarm(l, l.live)
	}
	finishStartup := func() (currentBootOutcome, error) {
		result := currentBootStartupOutcome(ctx, true, h, nil)
		if e := currentSwapSave(l.work, currentBootOutcomeFile, key, result); e != nil {
			return zero, e
		}
		return result, currentGuardDisarm(l, l.live)
	}
	if reverse {
		return rollback(fmt.Errorf("rollback was interrupted"))
	}
	if attempt {
		// The durable attempt was written only after forward placement and
		// installed-content verification. Services may have written new data
		// since then; do not compare that data to the original archive again.
		if err = currentBootCheckCompletedPlacement(l, key, false); err != nil {
			return zero, err
		}
		return finishStartup()
	}
	// Recheck all new content, including partially moved entries, before
	// continuing a previously interrupted forward transaction.
	if !newPlan {
		if err = h.verifyPrepared(ctx); err != nil {
			return rollback(fmt.Errorf("verify prepared tree: %w", err))
		}
	}
	if err = currentSwapResume(ctx, live, key, false, h.quiescent, nil); err != nil {
		return zero, err
	}
	if err = currentBootCheckPlacement(l, key, false); err != nil {
		return zero, err
	}
	if err = h.verifyInstalled(ctx); err != nil {
		return rollback(fmt.Errorf("verify installed tree: %w", err))
	}
	if err = currentSwapSave(l.work, currentBootAttemptFile, key, true); err != nil {
		return zero, err
	}
	return finishStartup()
}

// Data restoration and service health are separate results. No service error
// can select the old namespace after the new data has been verified.
func currentBootStartupOutcome(ctx context.Context, restored bool, h currentBootHooks, cause error) currentBootOutcome {
	startupErr := h.start(ctx, restored)
	if startupErr == nil {
		startupErr = h.health(ctx, restored)
	}
	var warning error
	if h.warnings != nil {
		warning = h.warnings()
	}
	result := currentBootOutcome{Version: 1, Restored: restored, Unverified: startupErr != nil || warning != nil || h.unverified != nil && h.unverified()}
	if reason := errors.Join(cause, startupErr, warning); reason != nil {
		result.Reason = reason.Error()
		if len(result.Reason) > 4096 {
			result.Reason = result.Reason[:4096]
		}
	}
	return result
}

func currentBootCheckPlacement(l currentSwapLayout, key []byte, reverse bool) error {
	return currentBootCheckPlacementAt(l, key, reverse, false)
}

// Only a caller that has authenticated the durable outcome may accept files
// created by the restarted services. The inactive tree is still checked
// exactly before its cleanup.
func currentBootCheckCompletedPlacement(l currentSwapLayout, key []byte, reverse bool) error {
	return currentBootCheckPlacementAt(l, key, reverse, true)
}

func currentBootCheckPlacementAt(l currentSwapLayout, key []byte, reverse, completed bool) error {
	var p currentSwapPlan
	if e := currentSwapLoad(l.work, currentSwapPlanFile, key, &p); e != nil {
		return e
	}
	if e := currentSwapPinned(l, p); e != nil {
		return e
	}
	a, e := currentSwapScan(l)
	if e != nil {
		return e
	}
	if completed {
		planned := make(map[string]bool, len(p.Entries))
		for _, entry := range p.Entries {
			planned[entry.Name] = true
		}
		for name, position := range a {
			if !planned[name] && position.Stage == 0 {
				delete(a, name)
			}
		}
	}
	next, e := currentSwapValidate(p, a, reverse)
	if e != nil {
		return e
	}
	if next != nil {
		return fmt.Errorf("namespace not converged")
	}
	return nil
}

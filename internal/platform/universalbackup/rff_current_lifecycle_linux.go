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
	Unverified bool `json:",omitempty"`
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
}

// currentBootConverge is called by an independent, single-instance boot worker,
// never by the live HTTP server. The durable attempt is created BEFORE starting
// restored services. A restart without a final outcome conservatively selects
// rollback. A failed stop never permits a namespace change. The boot guard is
// retained until the chosen system has started and passed health checks.
func currentBootConverge(ctx context.Context, live *os.File, key []byte, h currentBootHooks) (currentBootOutcome, error) {
	var zero currentBootOutcome
	if len(key) != 32 || h.quiescent == nil || h.verifyPrepared == nil || h.verifyInstalled == nil || h.start == nil || h.stop == nil || h.health == nil {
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
		if err = currentBootCheckPlacement(l, key, !outcome.Restored); err != nil {
			return zero, err
		}
		if err = h.start(ctx, outcome.Restored); err != nil {
			return outcome, err
		}
		if err = h.health(ctx, outcome.Restored); err != nil {
			return outcome, err
		}
		return outcome, currentGuardDisarm(l, l.live)
	}
	if !errors.Is(err, unix.ENOENT) {
		return zero, err
	}
	if err = h.quiescent(ctx); err != nil {
		return zero, fmt.Errorf("quiescence: %w", err)
	}
	var plan currentSwapPlan
	err = currentSwapLoad(l.work, currentSwapPlanFile, key, &plan)
	if errors.Is(err, unix.ENOENT) {
		if err = h.verifyPrepared(ctx); err != nil {
			return zero, err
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
	rollback := func() (currentBootOutcome, error) {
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
		if e := h.start(ctx, false); e != nil {
			return zero, e
		}
		if e := h.health(ctx, false); e != nil {
			return zero, e
		}
		result := currentBootOutcome{Version: 1, Restored: false, Unverified: h.unverified != nil && h.unverified()}
		if e := currentSwapSave(l.work, currentBootOutcomeFile, key, result); e != nil {
			return zero, e
		}
		return result, currentGuardDisarm(l, l.live)
	}
	if attempt || reverse {
		return rollback()
	}
	// Recheck all new content, including partially moved entries, before
	// continuing a previously interrupted forward transaction.
	if err = h.verifyPrepared(ctx); err != nil {
		return rollback()
	}
	if err = currentSwapResume(ctx, live, key, false, h.quiescent, nil); err != nil {
		return zero, err
	}
	if err = currentBootCheckPlacement(l, key, false); err != nil {
		return zero, err
	}
	if err = h.verifyInstalled(ctx); err != nil {
		return rollback()
	}
	if err = currentSwapSave(l.work, currentBootAttemptFile, key, true); err != nil {
		return zero, err
	}
	err = h.start(ctx, true)
	if err == nil {
		err = h.health(ctx, true)
	}
	if err != nil {
		// A cancelled or failed activation may have started some services. Stop
		// them and re-check quiescence before permitting rollback. No forced kill.
		if stopErr := h.stop(ctx); stopErr != nil {
			return zero, errors.Join(err, stopErr)
		}
		if qErr := h.quiescent(ctx); qErr != nil {
			return zero, errors.Join(err, qErr)
		}
		return rollback()
	}
	outcome = currentBootOutcome{Version: 1, Restored: true, Unverified: h.unverified != nil && h.unverified()}
	if err = currentSwapSave(l.work, currentBootOutcomeFile, key, outcome); err != nil {
		return zero, err
	}
	return outcome, currentGuardDisarm(l, l.live)
}

func currentBootCheckPlacement(l currentSwapLayout, key []byte, reverse bool) error {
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
	next, e := currentSwapValidate(p, a, reverse)
	if e != nil {
		return e
	}
	if next != nil {
		return fmt.Errorf("namespace not converged")
	}
	return nil
}

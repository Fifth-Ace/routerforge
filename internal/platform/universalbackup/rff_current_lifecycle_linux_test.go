//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCurrentBootLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		failHealth, failStop, priorAttempt, failVerify bool
		restored                                       bool
	}{
		{name: "success", restored: true},
		{name: "health-rollback", failHealth: true},
		{name: "failed-stop-blocks-rollback", failHealth: true, failStop: true},
		{name: "interrupted-activation", priorAttempt: true},
		{name: "invalid-installed-content", failVerify: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, f, key := currentSwapFixture(t)
			ctx := context.Background()
			running := false
			startedNew, startedOld := 0, 0
			if tc.priorAttempt {
				if e := currentSwapPrepare(f, key); e != nil {
					t.Fatal(e)
				}
				if e := currentSwapResume(ctx, f, key, false, currentFixtureQuiescent, nil); e != nil {
					t.Fatal(e)
				}
				l, e := currentSwapOpenLayout(f)
				if e != nil {
					t.Fatal(e)
				}
				e = currentSwapSave(l.work, currentBootAttemptFile, key, true)
				l.close()
				if e != nil {
					t.Fatal(e)
				}
			}
			h := currentBootHooks{
				quiescent: func(context.Context) error {
					if running {
						return errors.New("writer running")
					}
					return nil
				},
				verifyPrepared: func(context.Context) error { return nil },
				verifyInstalled: func(context.Context) error {
					if tc.failVerify {
						return errors.New("corrupt tree")
					}
					return nil
				},
				start: func(_ context.Context, new bool) error {
					running = true
					if new {
						startedNew++
					} else {
						startedOld++
					}
					return nil
				},
				stop: func(context.Context) error {
					if tc.failStop {
						return errors.New("cannot stop")
					}
					running = false
					return nil
				},
				health: func(_ context.Context, new bool) error {
					if new && tc.failHealth {
						return errors.New("unhealthy")
					}
					return nil
				},
			}
			o, e := currentBootConverge(ctx, f, key, h)
			if tc.failStop {
				if e == nil || startedOld != 0 {
					t.Fatal("unsafe rollback", o, e)
				}
				currentSwapAssert(t, root, false)
				// On the next boot the failed process is gone; durable attempt forces rollback.
				running = false
				h.stop = func(context.Context) error { running = false; return nil }
				o, e = currentBootConverge(ctx, f, key, h)
			}
			if e != nil || o.Version != 1 || o.Restored != tc.restored {
				t.Fatal(o, e)
			}
			if tc.priorAttempt || tc.failVerify {
				if startedNew != 0 {
					t.Fatal("unsafe activation")
				}
			}
			want := root
			if tc.restored {
				want = filepath.Join(root, currentSwapWork, "opt")
			}
			raw, e := os.ReadFile(filepath.Join(root, "bin/data"))
			if e != nil || string(raw) != want {
				t.Fatal("wrong live tree", string(raw), e)
			}
			raw, e = os.ReadFile(filepath.Join(root, "etc/init.d/rc.unslung"))
			if e != nil || string(raw) == currentGuardBody {
				t.Fatal("guard not released", e)
			}
			// A durable outcome may be read again; it must never move files again.
			running = false
			again, e := currentBootConverge(ctx, f, key, h)
			if e != nil || again != o {
				t.Fatal(again, e)
			}
		})
	}
}

func TestCurrentBootRejectsWritersBeforeMovement(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	h := currentBootHooks{quiescent: func(context.Context) error { return errors.New("writer") }, verifyPrepared: func(context.Context) error { return nil }, verifyInstalled: func(context.Context) error { return nil }, start: func(context.Context, bool) error { t.Fatal("unexpected start"); return nil }, stop: func(context.Context) error { return nil }, health: func(context.Context, bool) error { return nil }}
	if _, e := currentBootConverge(context.Background(), f, key, h); e == nil {
		t.Fatal("writer accepted")
	}
	currentSwapAssert(t, root, true)
	if _, e := os.Stat(filepath.Join(root, currentSwapWork, currentSwapPlanFile)); !os.IsNotExist(e) {
		t.Fatal("plan created", e)
	}
}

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
		name                                            string
		failHealth, failStart, priorAttempt, failVerify bool
		restored                                        bool
	}{
		{name: "success", restored: true},
		{name: "health-warning-retains-data", failHealth: true, restored: true},
		{name: "start-warning-retains-data", failStart: true, restored: true},
		{name: "interrupted-activation-resumes", priorAttempt: true, restored: true},
		{name: "invalid-installed-content", failVerify: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, f, key := currentSwapFixture(t)
			ctx := context.Background()
			running := false
			startedNew, startedOld := 0, 0
			validated := 0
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
				verifyPrepared: func(context.Context) error {
					validated++
					return nil
				},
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
						if tc.failStart {
							return errors.New("startup failed")
						}
					} else {
						startedOld++
					}
					return nil
				},
				stop: func(context.Context) error {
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
			if e != nil || o.Version != 1 || o.Restored != tc.restored {
				t.Fatal(o, e)
			}
			if !tc.priorAttempt && validated != 1 {
				t.Fatalf("prepared tree verified %d times", validated)
			}
			if !o.Restored && o.Reason == "" {
				t.Fatal("rollback cause missing from outcome")
			}
			if tc.failVerify && startedNew != 0 {
				t.Fatal("unsafe activation")
			}
			if tc.restored && (startedOld != 0 || startedNew != 1) {
				t.Fatal("restored data unexpectedly reversed or not started")
			}
			if (tc.failHealth || tc.failStart) && (!o.Unverified || o.Reason == "") {
				t.Fatal("startup failure was hidden", o)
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
			h.start = func(context.Context, bool) error { return nil }
			h.health = func(context.Context, bool) error { return nil }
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

func TestCompletedPlacementAllowsNewLiveWebDAVDirectory(t *testing.T) {
	root, live, key := currentSwapFixture(t)
	if err := currentSwapPrepare(live, key); err != nil {
		t.Fatal(err)
	}
	if err := currentSwapResume(context.Background(), live, key, false, currentFixtureQuiescent, nil); err != nil {
		t.Fatal(err)
	}
	layout, err := currentSwapOpenLayout(live)
	if err != nil {
		t.Fatal(err)
	}
	defer layout.close()
	if err := os.Mkdir(filepath.Join(root, ".webdav-temp"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := currentBootCheckPlacement(layout, key, false); err != nil {
		t.Fatal("native WebDAV directory blocked transaction", err)
	}
	if err := currentBootCheckCompletedPlacement(layout, key, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, currentSwapWork, "opt", "foreign"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := currentBootCheckCompletedPlacement(layout, key, false); err == nil {
		t.Fatal("inactive tree with a foreign name was accepted for cleanup")
	}
}

func TestCurrentBootWebDAVDuringExchange(t *testing.T) {
	root, live, key := currentSwapFixture(t)
	runtime := filepath.Join(root, ".webdav-temp")
	if err := os.Mkdir(runtime, 0700); err != nil {
		t.Fatal(err)
	}
	if err := currentSwapPrepare(live, key); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := currentSwapResume(context.Background(), live, key, false, currentFixtureQuiescent, func(string) error {
		calls++
		if calls == 1 {
			if err := os.Remove(runtime); err != nil {
				return err
			}
			return os.Mkdir(runtime, 0700)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Fatal("no exchange exercised")
	}
	if _, err := os.Stat(runtime); err != nil {
		t.Fatal("live runtime removed", err)
	}
	if _, err := os.Stat(filepath.Join(root, currentSwapWork, "opt", ".webdav-temp")); !os.IsNotExist(err) {
		t.Fatal("runtime moved", err)
	}
}

func TestCurrentBootStartupOutcome(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		start, health, warning error
		unverified             bool
	}{
		{name: "success"},
		{name: "start", start: errors.New("start failed")},
		{name: "health", health: errors.New("health failed")},
		{name: "warning", warning: errors.New("optional script")},
		{name: "unverified", unverified: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			h := currentBootHooks{start: func(context.Context, bool) error { return tc.start }, health: func(context.Context, bool) error { calls++; return tc.health }, warnings: func() error { return tc.warning }, unverified: func() bool { return tc.unverified }}
			got := currentBootStartupOutcome(context.Background(), true, h, nil)
			if !got.Restored || got.Version != 1 || got.Unverified != (tc.start != nil || tc.health != nil || tc.warning != nil || tc.unverified) {
				t.Fatal(got)
			}
			if (tc.start != nil || tc.health != nil || tc.warning != nil) && got.Reason == "" {
				t.Fatal("missing reason", got)
			}
			if tc.start != nil && calls != 0 {
				t.Fatal("health called after startup failure")
			}
		})
	}
}

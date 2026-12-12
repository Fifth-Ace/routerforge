//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func currentSwapFixture(t *testing.T) (string, *os.File, []byte) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("root-owned metadata fixture")
	}
	root := t.TempDir()
	stage := filepath.Join(root, currentSwapWork, "opt")
	for _, d := range []string{stage, filepath.Join(root, "lost+found"), filepath.Join(stage, "lost+found"), filepath.Join(root, "etc", "init.d"), filepath.Join(stage, "etc", "init.d")} {
		if e := os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, d := range []string{root, stage} {
		for _, n := range []string{"bin", "var"} {
			if e := os.Mkdir(filepath.Join(d, n), 0755); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(filepath.Join(d, n, "data"), []byte(d), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if e := os.WriteFile(filepath.Join(d, "etc", "init.d", "rc.unslung"), []byte("#!/bin/sh\n# original "+d+"\n"), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(d, "etc", "version"), []byte(d), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, x := range []struct{ d, n string }{{root, "old-only"}, {stage, "new-only"}} {
		if e := os.WriteFile(filepath.Join(x.d, x.n), []byte(x.n), 0600); e != nil {
			t.Fatal(e)
		}
	}
	f, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	if e = currentGuardArm(l, l.stage); e != nil {
		t.Fatal(e)
	}
	if e = currentGuardArm(l, l.live); e != nil {
		t.Fatal(e)
	}
	return root, f, bytes.Repeat([]byte{0xab}, 32)
}
func currentSwapAssert(t *testing.T, root string, reverse bool) {
	t.Helper()
	stage := filepath.Join(root, currentSwapWork, "opt")
	liveWant, stageWant := stage, root
	if reverse {
		liveWant, stageWant = root, stage
	}
	for _, x := range []struct{ d, w string }{{root, liveWant}, {stage, stageWant}} {
		for _, n := range []string{"bin/data", "var/data", "etc/version"} {
			b, e := os.ReadFile(filepath.Join(x.d, n))
			if e != nil || string(b) != x.w {
				t.Fatalf("%s/%s: %q %v", x.d, n, b, e)
			}
		}
		b, e := os.ReadFile(filepath.Join(x.d, "etc/init.d/rc.unslung"))
		if e != nil || string(b) != currentGuardBody {
			t.Fatal("guard missing", e)
		}
	}
	oldSide, newSide := stage, root
	if reverse {
		oldSide, newSide = root, stage
	}
	for _, x := range []struct{ n, present, absent string }{{"old-only", oldSide, newSide}, {"new-only", newSide, oldSide}} {
		if _, e := os.Stat(filepath.Join(x.present, x.n)); e != nil {
			t.Fatal(e)
		}
		if _, e := os.Lstat(filepath.Join(x.absent, x.n)); !os.IsNotExist(e) {
			t.Fatal("unexpected one-sided entry", x, e)
		}
	}
	for _, d := range []string{root, stage} {
		ns, e := os.ReadDir(filepath.Join(d, "lost+found"))
		if e != nil || len(ns) != 0 {
			t.Fatal("lost+found changed", e)
		}
	}
}
func TestCurrentSwapResumeEveryBoundary(t *testing.T) {
	for cut := 1; cut <= 5; cut++ {
		for _, reverse := range []bool{false, true} {
			t.Run(strings.Join([]string{string(rune('0' + cut)), map[bool]string{true: "rollback", false: "forward"}[reverse]}, "/"), func(t *testing.T) {
				root, f, key := currentSwapFixture(t)
				if e := currentSwapPrepare(f, key); e != nil {
					t.Fatal(e)
				}
				n := 0
				e := currentSwapResume(context.Background(), f, key, false, currentFixtureQuiescent, func(name string) error {
					n++
					if _, e := os.Stat(filepath.Join(root, "etc/init.d/rc.unslung")); e != nil {
						t.Fatal("lost boot anchor", name, e)
					}
					if n == cut {
						return context.Canceled
					}
					return nil
				})
				if !errors.Is(e, context.Canceled) {
					t.Fatalf("expected interruption, moves=%d: %v", n, e)
				}
				// Reopen the volume after interruption, so no state is inherited in memory.
				again, e := os.Open(root)
				if e != nil {
					t.Fatal(e)
				}
				defer again.Close()
				if e = currentSwapResume(context.Background(), again, key, reverse, currentFixtureQuiescent, nil); e != nil {
					t.Fatal(e)
				}
				currentSwapAssert(t, root, reverse)
				if e = currentSwapResume(context.Background(), again, key, false, currentFixtureQuiescent, nil); e != nil {
					t.Fatal(e)
				}
				currentSwapAssert(t, root, reverse)
			})
		}
	}
}
func TestCurrentSwapRejectsForeignAndTamper(t *testing.T) {
	for _, kind := range []string{"foreign", "replaced", "journal", "wrong-key", "rollback-tamper", "workspace-link"} {
		t.Run(kind, func(t *testing.T) {
			root, f, key := currentSwapFixture(t)
			if e := currentSwapPrepare(f, key); e != nil {
				t.Fatal(e)
			}
			work := filepath.Join(root, currentSwapWork)
			switch kind {
			case "foreign":
				if e := os.WriteFile(filepath.Join(root, "foreign"), []byte("foreign"), 0600); e != nil {
					t.Fatal(e)
				}
			case "replaced":
				if e := os.Rename(filepath.Join(root, "var"), filepath.Join(work, "parked-var")); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(filepath.Join(root, "var"), 0755); e != nil {
					t.Fatal(e)
				}
			case "journal":
				if e := os.WriteFile(filepath.Join(work, currentSwapPlanFile), []byte(`{"Payload":{},"MAC":"00"}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "wrong-key":
				key[0] ^= 1
			case "rollback-tamper":
				if e := os.WriteFile(filepath.Join(work, currentSwapReverseFile), []byte("bad"), 0600); e != nil {
					t.Fatal(e)
				}
			case "workspace-link":
				if e := os.Rename(work, filepath.Join(root, "parked")); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink("parked", work); e != nil {
					t.Fatal(e)
				}
			}
			moves := 0
			if e := currentSwapResume(context.Background(), f, key, false, currentFixtureQuiescent, func(string) error { moves++; return nil }); e == nil || moves != 0 {
				t.Fatalf("unsafe transaction accepted %s: %v / %d", kind, e, moves)
			}
			b, e := os.ReadFile(filepath.Join(root, "bin/data"))
			if e != nil || string(b) != root {
				t.Fatal("live data changed", e)
			}
		})
	}
}
func TestCurrentSwapExclusiveJournalAndLock(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	if e := currentSwapPrepare(f, key); e != nil {
		t.Fatal(e)
	}
	if e := currentSwapPrepare(f, key); !errors.Is(e, unix.EEXIST) {
		t.Fatal("journal replaced", e)
	}
	w, e := os.Open(filepath.Join(root, currentSwapWork))
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	if e = unix.Flock(int(w.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		t.Fatal(e)
	}
	defer unix.Flock(int(w.Fd()), unix.LOCK_UN)
	if e = currentSwapResume(context.Background(), f, key, false, currentFixtureQuiescent, nil); !errors.Is(e, unix.EWOULDBLOCK) {
		t.Fatal("second worker admitted", e)
	}
}
func TestCurrentSwapBootAnchorRequired(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	if e := os.Rename(filepath.Join(root, currentSwapWork, "opt/etc"), filepath.Join(root, currentSwapWork, "opt/not-etc")); e != nil {
		t.Fatal(e)
	}
	if e := currentSwapPrepare(f, key); e == nil {
		t.Fatal("missing boot anchor accepted")
	}
}

func currentFixtureQuiescent(context.Context) error { return nil }

func TestCurrentSwapStopsWhenWriterAppearsBetweenMoves(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "forward", true: "rollback"}[reverse], func(t *testing.T) {
			_, live, key := currentSwapFixture(t)
			ctx := context.Background()
			if err := currentSwapPrepare(live, key); err != nil {
				t.Fatal(err)
			}
			if reverse {
				if err := currentSwapResume(ctx, live, key, false, currentFixtureQuiescent, nil); err != nil {
					t.Fatal(err)
				}
			}
			writer := errors.New("writer appeared")
			moves := 0
			err := currentSwapResume(ctx, live, key, reverse, func(context.Context) error {
				if moves != 0 {
					return writer
				}
				return nil
			}, func(string) error { moves++; return nil })
			if !errors.Is(err, writer) || moves != 1 {
				t.Fatalf("moves=%d err=%v", moves, err)
			}
			if err := currentSwapResume(ctx, live, key, reverse, currentFixtureQuiescent, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCurrentSwapInstallQueueBlocksMutation(t *testing.T) {
	root, live, key := currentSwapFixture(t)
	ctx := context.Background()
	for _, path := range []string{root, filepath.Join(root, currentSwapWork, "opt")} {
		queue := filepath.Join(path, "install")
		if err := os.Mkdir(queue, 0700); err != nil {
			t.Fatal(err)
		}
		payload := filepath.Join(queue, "pending.ipk")
		if err := os.WriteFile(payload, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := currentSwapPrepare(live, key); err == nil || !strings.Contains(err.Error(), "install queue") {
			t.Fatalf("unblocked queue: %v", err)
		}
		if err := os.Remove(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := currentSwapPrepare(live, key); err != nil {
		t.Fatal(err)
	}
	moves := 0
	err := currentSwapResume(ctx, live, key, false, currentFixtureQuiescent, func(string) error {
		moves++
		if moves == 1 {
			return os.WriteFile(filepath.Join(root, "install", "pending.ipk"), []byte("fixture"), 0600)
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "install queue") || moves != 1 {
		t.Fatalf("moves=%d err=%v", moves, err)
	}
}

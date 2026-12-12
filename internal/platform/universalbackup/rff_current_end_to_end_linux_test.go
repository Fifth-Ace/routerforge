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

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

// This fixture deliberately uses the real RFF codec, extraction/read-back,
// content seal and real filesystem exchanges. It never executes archived
// binaries or touches /opt. The service callbacks model lifecycle failures;
// native Keenetic startup remains a separate hardware acceptance requirement.
func currentRFFBootFixture(t *testing.T, archive *os.File, archiveKey, expected string, failHealth bool) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	for _, d := range []string{"etc/init.d", "bin", "lost+found", "tmp"} {
		if e := os.MkdirAll(filepath.Join(root, d), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(root, "etc/init.d/rc.unslung"), []byte("#!/bin/sh\n# original fixture\n"), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(filepath.Join(root, "etc/init.d/rc.unslung"), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "bin/original-marker"), []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	live, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer live.Close()
	key := bytes.Repeat([]byte{0x9a}, 32)
	r, e := stageCurrentRFF(ctx, live, archive, archiveKey, key, func() error { return nil }, nil)
	if e != nil || r.SHA256 != expected {
		t.Fatalf("actual RFF stage: %+v %v", r, e)
	}
	ready, e := sealCurrentRFF(ctx, live, key)
	if e != nil || ready.ArchiveDigest != expected {
		t.Fatal(ready, e)
	}
	l, e := currentSwapOpenLayout(live)
	if e != nil {
		t.Fatal(e)
	}
	// Test-only stand-in for the as-yet unimplemented native boot admission.
	e = currentGuardArm(l, l.live)
	l.close()
	if e != nil {
		t.Fatal(e)
	}
	running := false
	startedNew, startedOld := 0, 0
	hooks := currentBootHooks{
		quiescent: func(context.Context) error {
			if running {
				return errors.New("services running")
			}
			return nil
		},
		verifyPrepared:  func(c context.Context) error { return verifyCurrentRFFContent(c, live, key, expected, false) },
		verifyInstalled: func(c context.Context) error { return verifyCurrentRFFContent(c, live, key, expected, true) },
		start: func(_ context.Context, new bool) error {
			running = true
			if new {
				startedNew++
			} else {
				startedOld++
			}
			return nil
		},
		stop: func(context.Context) error { running = false; return nil },
		health: func(_ context.Context, new bool) error {
			if new && failHealth {
				return errors.New("fixture health failure")
			}
			return nil
		},
	}
	o, e := currentBootConverge(ctx, live, key, hooks)
	if e != nil || o.Version != 1 || o.Restored == failHealth || startedNew != 1 {
		t.Fatal(o, e, startedNew, startedOld)
	}
	if failHealth {
		if raw, e := os.ReadFile(filepath.Join(root, "bin/original-marker")); e != nil || string(raw) != "old" || startedOld != 1 {
			t.Fatal("rollback failed", string(raw), e)
		}
	} else {
		if _, e = os.Stat(filepath.Join(root, "bin/original-marker")); !os.IsNotExist(e) {
			t.Fatal("old marker retained live", e)
		}
		if raw, e := os.ReadFile(filepath.Join(root, currentSwapWork, "opt/bin/original-marker")); e != nil || string(raw) != "old" {
			t.Fatal("old safety tree lost", e)
		}
		if st, e := os.Stat(filepath.Join(root, "tmp")); e != nil || st.Mode() != os.ModeDir|os.ModeSticky|0777 {
			t.Fatal("volatile tmp not recreated", st, e)
		}
		if _, e = os.Stat(filepath.Join(root, "lib/opkg/status")); e != nil {
			t.Fatal(e)
		}
	}
	t.Logf("RFF digest verified; entries=%d bytes=%d; restored=%v", r.Entries, r.Bytes, o.Restored)
}

func TestCurrentRFFFullLifecycleRealCodec(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root required for numeric RFF metadata")
	}
	for _, enc := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			t.Run(map[bool]string{true: "encrypted", false: "plain"}[enc]+"/"+map[bool]string{true: "rollback", false: "success"}[fail], func(t *testing.T) {
				src := t.TempDir()
				for n, b := range map[string]string{"etc/init.d/rc.unslung": "#!/bin/sh\n# archived init\n", "bin/opkg": "fixture-opkg", "lib/opkg/status": "fixture database", "etc/app.conf": "restored"} {
					p := filepath.Join(src, n)
					if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
						t.Fatal(e)
					}
					if e := os.WriteFile(p, []byte(b), 0755); e != nil {
						t.Fatal(e)
					}
					if e := os.Chmod(p, 0755); e != nil {
						t.Fatal(e)
					}
				}
				for _, n := range []string{"etc", "etc/init.d", "bin", "lib", "lib/opkg"} {
					if e := os.Chmod(filepath.Join(src, n), 0755); e != nil {
						t.Fatal(e)
					}
				}
				if e := os.Mkdir(filepath.Join(src, "tmp"), 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(filepath.Join(src, "lost+found"), 0700); e != nil {
					t.Fatal(e)
				}
				d, e := openRoot(src)
				if e != nil {
					t.Fatal(e)
				}
				defer d.Close()
				f, e := os.CreateTemp(t.TempDir(), "rff-")
				if e != nil {
					t.Fatal(e)
				}
				defer f.Close()
				key := ""
				if enc {
					key = strings.Repeat("ab", 32)
				}
				captured, e := captureRFF(context.Background(), d, f, key, fb.Options{Budget: fb.Budget{Bytes: 64 << 20, Entries: 1024, Metadata: 8 << 20}, Exclude: []string{"opt/tmp"}}, nil, RFFOptions{Encrypted: enc})
				if e != nil {
					t.Fatal(e)
				}
				if e = f.Sync(); e != nil {
					t.Fatal(e)
				}
				currentRFFBootFixture(t, f, key, captured.SHA256, fail)
			})
		}
	}
}

func TestCurrentRFFActualAcceptedArchive(t *testing.T) {
	path := os.Getenv("RF_CURRENT_REAL_RFF")
	digest := os.Getenv("RF_CURRENT_REAL_RFF_SHA256")
	if path == "" {
		t.Skip("real archive supplied only by private acceptance runner")
	}
	if os.Geteuid() != 0 || !currentHexDigest(digest) {
		t.Fatal("real archive acceptance requires root and exact digest")
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	// The previously accepted user archive is unencrypted. No archived code is run.
	t.Run("success", func(t *testing.T) { currentRFFBootFixture(t, f, "", digest, false) })
	t.Run("rollback", func(t *testing.T) { currentRFFBootFixture(t, f, "", digest, true) })
}

func TestCurrentStageRFFRejectsNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires nonroot process")
	}
	called := false
	_, err := stageCurrentRFF(context.Background(), nil, nil, "", make([]byte, 32), func() error {
		called = true
		return nil
	}, nil)
	if !errors.Is(err, ErrOffline) || called {
		t.Fatalf("nonroot stage did not reject before accessing input: %v", err)
	}
}

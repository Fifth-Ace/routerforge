//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestOfflinePromotion(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to preserve numeric owners")
	}
	_, raw, _ := offlineFixture(t)
	ctx := context.Background()
	verified, err := scanOffline(ctx, bytes.NewReader(raw), offlineTestKey, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []string{"resume-before-first", "resume", "resume-before-root-metadata", "tampered-journal", "changed-inode", "unexpected-target-resume", "missing-lost-found", "nonempty-lost-found", "collision", "late-collision", "changed", "extra", "bad-receipt", "bad-key", "wrong-sha", "cancel"} {
		t.Run(test, func(t *testing.T) {
			target := t.TempDir()
			lost := filepath.Join(target, "lost+found")
			if test != "missing-lost-found" {
				if err := os.Mkdir(lost, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if test == "nonempty-lost-found" {
				if err := os.WriteFile(filepath.Join(lost, "orphan"), []byte("orphan"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			d, err := os.Open(target)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			recovered, err := restoreOfflineToVolume(ctx, bytes.NewReader(raw), d, target, offlineTestKey, verified.SHA256, nil)
			if err != nil {
				t.Fatal(err)
			}
			stage := filepath.Base(filepath.Dir(recovered.Path))
			wrapper := filepath.Join(target, stage)
			journal := filepath.Join(wrapper, offlineJournal)
			originalKey, digest := offlineTestKey, verified.SHA256
			active := ctx
			stable := func() error { return nil }
			boundary := 0
			switch test {
			case "collision":
				if err = os.WriteFile(filepath.Join(target, "bin"), []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			case "late-collision":
				calls := 0
				stable = func() error {
					calls++
					if calls == 2 {
						return os.WriteFile(filepath.Join(target, "absolute"), []byte("existing"), 0600)
					}
					return nil
				}
			case "changed":
				f := filepath.Join(recovered.Path, "bin/app")
				before, err := os.Stat(f)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(f, []byte("evil bytes"), 0751); err != nil {
					t.Fatal(err)
				}
				if err = os.Chtimes(f, before.ModTime(), before.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "extra":
				if err = os.WriteFile(filepath.Join(recovered.Path, "surprise"), []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
			case "bad-receipt":
				if err = os.WriteFile(filepath.Join(wrapper, "READY"), []byte(strings.Repeat("0", 64)+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "bad-key":
				originalKey = strings.Repeat("a", 64)
			case "wrong-sha":
				digest = strings.Repeat("1", 64)
				if err = os.WriteFile(filepath.Join(wrapper, "READY"), []byte(digest+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				c, cancel := context.WithCancel(ctx)
				cancel()
				active = c
			case "resume-before-first", "resume", "resume-before-root-metadata", "tampered-journal", "changed-inode", "unexpected-target-resume":
				boundary = 3
				if test == "resume-before-first" {
					boundary = 2
				}
				if test == "resume-before-root-metadata" {
					boundary = 4
				}
				calls := 0
				stable = func() error {
					calls++
					if calls == boundary {
						return context.Canceled
					}
					return nil
				}
			}
			_, err = promoteOfflineTree(active, d, bytes.NewReader(raw), "", stage, originalKey, digest, false, stable, nil)
			if err == nil {
				t.Fatal("expected interruption or refusal")
			}
			if test == "collision" || test == "late-collision" {
				name := "bin"
				if test == "late-collision" {
					name = "absolute"
				}
				got, err := os.ReadFile(filepath.Join(target, name))
				if err != nil || string(got) != "existing" {
					t.Fatalf("destination overwritten: %q, %v", got, err)
				}
			}
			if boundary == 0 {
				if test != "late-collision" {
					if _, err := os.Stat(journal); !os.IsNotExist(err) {
						t.Fatalf("journal unexpectedly created: %v", err)
					}
				}
				return
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected interruption: %v", err)
			}
			for i, name := range []string{"absolute", "bin"} {
				_, err := os.Lstat(filepath.Join(target, name))
				if (i < boundary-2 && err != nil) || (i >= boundary-2 && !os.IsNotExist(err)) {
					t.Fatalf("unexpected placement before resume: %s, %v", name, err)
				}
			}
			plan, err := os.ReadFile(journal)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(plan, []byte(offlineTestKey)) {
				t.Fatal("journal contains the recovery key")
			}
			if test == "tampered-journal" || test == "unexpected-target-resume" || test == "changed-inode" {
				if test == "tampered-journal" {
					// An insignificant JSON whitespace change is still a different journal.
					plan = append(plan, ' ')
					if err := os.WriteFile(journal, plan, 0600); err != nil {
						t.Fatal(err)
					}
				} else if test == "changed-inode" {
					name := filepath.Join(target, "absolute")
					if err := os.Rename(name, filepath.Join(t.TempDir(), "original")); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink("/opt/bin/app", name); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.WriteFile(filepath.Join(target, "unexpected"), []byte("data"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := promoteOfflineTree(ctx, d, bytes.NewReader(raw), "", stage, originalKey, digest, true, func() error { return nil }, nil); err == nil {
					t.Fatal("resume accepted an unexpected change")
				}
				if _, err := os.Lstat(filepath.Join(target, "bin")); !os.IsNotExist(err) {
					t.Fatalf("resume moved a file: %v", err)
				}
				return
			}
			if _, err := promoteOfflineTree(ctx, d, bytes.NewReader(raw), "", stage, originalKey, digest, false, func() error { return nil }, nil); err == nil {
				t.Fatal("repeated initial promotion accepted")
			}
			for i := 0; i < 2; i++ {
				if _, err := promoteOfflineTree(ctx, d, bytes.NewReader(raw), "", stage, originalKey, digest, true, func() error { return nil }, nil); err != nil {
					t.Fatal(err)
				}
			}
			if after, err := os.ReadFile(journal); err != nil || !bytes.Equal(plan, after) {
				t.Fatal("resume changed the journal", err)
			}
			if st, err := os.Stat(lost); err != nil || st.Mode() != os.ModeDir|0700 {
				t.Fatal("lost+found was changed", err)
			}
			a, err := os.Stat(filepath.Join(target, "bin/app"))
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.Stat(filepath.Join(target, "bin/app-hard"))
			if err != nil || !os.SameFile(a, b) || a.Mode().Perm() != 0751 || a.Sys().(*syscall.Stat_t).Uid != 123 || a.Sys().(*syscall.Stat_t).Gid != 456 {
				t.Fatalf("promoted metadata: %v / %v / %v", a, b, err)
			}
			if value, err := os.Readlink(filepath.Join(target, "bin/app-soft")); err != nil || value != "app" {
				t.Fatalf("symlink = %q, %v", value, err)
			}
			if _, err := os.Stat(filepath.Join(wrapper, "READY")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOfflineMetadataWalk(t *testing.T) {
	source, _, want := offlineFixture(t)
	if os.Geteuid() != 0 {
		t.Skip("fixture lost+found must be root-owned")
	}
	if err := os.Mkdir(filepath.Join(source, "lost+found"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := openRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	mount, err := mountID(root)
	if err != nil {
		t.Fatal(err)
	}
	walk := func() (OfflineResult, error) {
		w := offlineCapture{ctx: context.Background(), mount: mount, links: map[offlineInode]*offlineLink{}}
		err := w.visit(root, "opt", "")
		if err == nil {
			err = w.checkLinks()
		}
		return w.result, err
	}
	got, err := walk()
	if err != nil || got.Entries != want.Entries || got.Bytes != want.Bytes || !got.EmptyLostFound {
		t.Fatalf("metadata walk: %+v, %v", got, err)
	}
	if n := offlineRequiredSpace(got.Bytes, got.Entries, 4096); n <= 2*got.Bytes+fullReserve {
		t.Fatal(n)
	}
	if err = os.WriteFile(filepath.Join(source, "lost+found/orphan"), []byte("orphan"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = walk(); err == nil || !strings.Contains(err.Error(), "opt/lost+found") {
		t.Fatalf("nonempty lost+found: %v", err)
	}
}

func TestOfflinePreflightRejectsUnqualifiedVolumesAndSpace(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	if _, err := OfflinePreflight(context.Background(), source, target); err == nil {
		t.Fatal("ordinary directories accepted as independent ext4 volumes")
	}
	for _, dir := range []string{source, target} {
		names, err := os.ReadDir(dir)
		if err != nil || len(names) != 0 {
			t.Fatalf("preflight changed %s: %v, %v", dir, names, err)
		}
	}
	for _, budget := range []struct {
		bytes  int64
		inodes uint64
	}{{199, 100}, {200, 17}} {
		if err := checkOfflineSpace(200, 10, budget.bytes, budget.inodes); !errors.Is(err, ErrFullSpace) {
			t.Fatalf("insufficient space accepted: %+v", budget)
		}
	}
	if err := checkOfflineSpace(200, 10, 200, 18); err != nil {
		t.Fatal(err)
	}
}

func TestOfflineTargetLostFoundReadOnly(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root-owned lost+found")
	}
	root := t.TempDir()
	name := filepath.Join(root, "lost+found")
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1600000000, 0)
	if err := os.Chtimes(name, old, time.Now()); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	mount, err := mountID(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = targetOfflineLostFound(d, mount); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if st.Sys().(*syscall.Stat_t).Atim.Nano() != old.UnixNano() {
		t.Fatal("metadata-only validation updated target atime")
	}
}

func TestOfflineRejectLegacyLostFoundPromotion(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root-owned staging wrapper")
	}
	ctx := context.Background()
	raw := makeOfflineTar(t, []*tar.Header{
		{Name: "opt", Typeflag: tar.TypeDir, Mode: 0755},
		{Name: "opt/lost+found", Typeflag: tar.TypeDir, Mode: 0700},
	})
	v, err := scanOffline(ctx, bytes.NewReader(raw), offlineTestKey, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err = os.Mkdir(filepath.Join(target, "lost+found"), 0700); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	out, err := restoreOfflineToVolume(ctx, bytes.NewReader(raw), d, target, offlineTestKey, v.SHA256, nil)
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Dir(out.Path)
	_, err = promoteOfflineTree(ctx, d, bytes.NewReader(raw), "", filepath.Base(wrapper), offlineTestKey, v.SHA256, false, func() error { return nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "opt/lost+found") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wrapper, offlineJournal)); !os.IsNotExist(err) {
		t.Fatalf("journal unexpectedly created: %v", err)
	}
}

//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"golang.org/x/sys/unix"
)

func TestRFFWorkerDetachedLifecycle(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to preserve numeric owners")
	}
	for _, encrypted := range []bool{false, true} {
		name := "plain"
		if encrypted {
			name = "encrypted"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			src := t.TempDir()
			app := filepath.Join(src, "app")
			if err := os.WriteFile(app, []byte("original"), 0751); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(app, 123, 456); err != nil {
				t.Fatal(err)
			}
			if err := unix.Setxattr(app, "user.worker", []byte("retained"), 0); err != nil {
				t.Fatal(err)
			}
			when := time.Unix(1600000000, 123456789)
			if err := os.Chtimes(app, when, when); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(app, filepath.Join(src, "hard")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("app", filepath.Join(src, "sym")); err != nil {
				t.Fatal(err)
			}
			if err := unix.Mkfifo(filepath.Join(src, "pipe"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(src, "tmp"), 0700); err != nil {
				t.Fatal(err)
			}
			// A full copy must include an unregistered application and its dependencies.
			applicationFiles := map[string]string{
				"bin/third-party":                    "application executable",
				"etc/third-party/settings.conf":      "enabled=1",
				"var/lib/third-party/application.db": "offline database fixture",
				"lib/libthird-party.so":              "bundled dependency",
				"lib/opkg/status":                    "Package: third-party\nStatus: install ok installed\n",
			}
			for name, contents := range applicationFiles {
				path := filepath.Join(src, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(contents), 0640); err != nil {
					t.Fatal(err)
				}
			}
			root, err := openRoot(src)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			budget := fb.Budget{Bytes: 64 << 20, Entries: 1024, Metadata: 8 << 20}
			key := strings.Repeat("ab", 32)
			archiveKey := ""
			if encrypted {
				archiveKey = key
			}
			var archive bytes.Buffer
			captured, err := captureRFF(ctx, root, &archive, archiveKey, fb.Options{Budget: budget, Exclude: []string{"opt/tmp"}}, nil, RFFOptions{Encrypted: encrypted})
			if err != nil {
				t.Fatal(err)
			}
			dst := t.TempDir()
			if err = os.Mkdir(filepath.Join(dst, "lost+found"), 0700); err != nil {
				t.Fatal(err)
			}
			d, err := os.Open(dst)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			id := strings.Repeat("9", 32)
			wrapper := filepath.Join(dst, ".rff-recovery-"+id)
			final := filepath.Join(dst, "rff-restored-"+id)
			stable := func() error { return nil }
			run := func(action, hash, secret string, check func() error) (RFFWorkerResult, error) {
				return runRFFWorker(ctx, d, bytes.NewReader(archive.Bytes()), action, id, hash, secret, "test-disk", budget, check, nil)
			}
			if _, err = run("stage", strings.Repeat("0", 64), key, stable); !errors.Is(err, ErrRestorePlan) {
				t.Fatalf("wrong digest: %v", err)
			}
			if encrypted {
				if _, err = run("stage", captured.SHA256, strings.Repeat("0", 64), stable); err == nil {
					t.Fatal("wrong key accepted")
				}
			}
			if _, err = os.Stat(wrapper); !os.IsNotExist(err) {
				t.Fatal("invalid input wrote target", err)
			}
			unexpected := filepath.Join(dst, "existing-installation")
			if err := os.Mkdir(unexpected, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := run("stage", captured.SHA256, key, stable); err == nil {
				t.Fatal("target with existing files was accepted")
			}
			if err := os.Remove(unexpected); err != nil {
				t.Fatal(err)
			}
			preflight, err := run("preflight", captured.SHA256, key, stable)
			if err != nil || preflight.State != "target_verified" {
				t.Fatalf("preflight: %+v %v", preflight, err)
			}
			if _, err := os.Stat(wrapper); !os.IsNotExist(err) {
				t.Fatal("preflight wrote target", err)
			}
			staged, err := run("stage", captured.SHA256, key, stable)
			if err != nil || staged.State != "staged" || staged.Omissions != 1 {
				t.Fatalf("stage: %+v %v", staged, err)
			}
			status, err := run("status", captured.SHA256, key, stable)
			if err != nil || status.State != "staged" {
				t.Fatalf("staging status: %+v %v", status, err)
			}
			for name, contents := range applicationFiles {
				path := filepath.Join(wrapper, "opt", name)
				data, err := os.ReadFile(path)
				if err != nil || string(data) != contents {
					t.Fatalf("full restore of %q: contents %q, error %v", name, data, err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0640 {
					t.Fatalf("full restore of %q: metadata %v, error %v", name, info, err)
				}
			}
			prior, err := os.Stat(filepath.Join(wrapper, "opt", "app"))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Mkdir(final, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err = run("promote", captured.SHA256, key, stable); err == nil {
				t.Fatal("collision accepted")
			}
			if err = os.Remove(final); err != nil {
				t.Fatal(err)
			}
			interrupt := func(marker string) func() error {
				return func() error {
					if _, err := os.Stat(filepath.Join(wrapper, marker)); err == nil {
						return context.Canceled
					}
					return nil
				}
			}
			if _, err = run("promote", captured.SHA256, key, interrupt("PROMOTE")); !errors.Is(err, context.Canceled) {
				t.Fatalf("promotion interruption: %v", err)
			}
			restored, err := run("resume", captured.SHA256, key, stable)
			if err != nil || restored.State != "restored" {
				t.Fatalf("resume: %+v %v", restored, err)
			}
			if _, err = run("resume", captured.SHA256, key, stable); err != nil {
				t.Fatal(err)
			}
			app2 := filepath.Join(final, "app")
			a, err := os.Stat(app2)
			if err != nil {
				t.Fatal(err)
			}
			h, err := os.Stat(filepath.Join(final, "hard"))
			if err != nil || !os.SameFile(a, h) || !os.SameFile(a, prior) || a.Mode().Perm() != 0751 || !a.ModTime().Equal(when) {
				t.Fatal("promoted metadata mismatch", err)
			}
			raw := a.Sys().(*syscall.Stat_t)
			if raw.Uid != 123 || raw.Gid != 456 {
				t.Fatal("numeric owner changed")
			}
			attr := make([]byte, 16)
			n, err := unix.Getxattr(app2, "user.worker", attr)
			if err != nil || string(attr[:n]) != "retained" {
				t.Fatal("xattr mismatch", err)
			}
			if link, err := os.Readlink(filepath.Join(final, "sym")); err != nil || link != "app" {
				t.Fatal(link, err)
			}
			if fifo, err := os.Lstat(filepath.Join(final, "pipe")); err != nil || fifo.Mode()&os.ModeNamedPipe == 0 {
				t.Fatal("FIFO not preserved", err)
			}
			if _, err = os.Lstat(filepath.Join(final, "tmp")); !os.IsNotExist(err) {
				t.Fatal("omission restored", err)
			}
			if _, err := run("rollback", captured.SHA256, key, func() error { return ErrOffline }); !errors.Is(err, ErrOffline) {
				t.Fatalf("changed mount identity was accepted: %v", err)
			}
			if err := os.Chmod(app2, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := run("rollback", captured.SHA256, key, stable); !errors.Is(err, ErrRestorePlan) {
				t.Fatalf("changed metadata was accepted: %v", err)
			}
			if _, err := os.Stat(filepath.Join(wrapper, "ROLLBACK")); !os.IsNotExist(err) {
				t.Fatal("damaged tree authorized rollback", err)
			}
			if err := os.Chmod(app2, 0751); err != nil {
				t.Fatal(err)
			}
			// Replaying the PROMOTE journal under a different name must not authorize rollback.
			data, err := os.ReadFile(filepath.Join(wrapper, "PROMOTE"))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(wrapper, "ROLLBACK"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = run("resume", captured.SHA256, key, stable); err == nil {
				t.Fatal("journal replay accepted")
			}
			if err = os.Remove(filepath.Join(wrapper, "ROLLBACK")); err != nil {
				t.Fatal(err)
			}
			if _, err = run("rollback", captured.SHA256, key, interrupt("ROLLBACK")); !errors.Is(err, context.Canceled) {
				t.Fatalf("rollback interruption: %v", err)
			}
			rolled, err := run("resume", captured.SHA256, key, stable)
			if err != nil || rolled.State != "rolled_back" {
				t.Fatalf("rollback resume: %+v %v", rolled, err)
			}
			if _, err = run("resume", captured.SHA256, key, stable); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(final); !os.IsNotExist(err) {
				t.Fatal("publication remained", err)
			}
			if data, err = os.ReadFile(app); err != nil || string(data) != "original" {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestRFFWorkerRejectsOrdinaryVolume(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "input.rff")
	if err := os.WriteFile(src, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunRFFWorker(context.Background(), "stage", src, root, strings.Repeat("9", 32), strings.Repeat("0", 64), strings.Repeat("a", 64), nil); err == nil {
		t.Fatal("ordinary directory accepted as independent filesystem")
	}
}

func TestWorkerReadbackLegacySymlinkMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "getty")
	if err := os.Symlink("busybox", path); err != nil {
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
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	h := tar.Header{Name: "opt/getty", Typeflag: tar.TypeSymlink, Mode: 0755, Uid: os.Geteuid(), Gid: os.Getegid(), ModTime: fi.ModTime(), Linkname: "busybox"}
	locate := func(string) (*os.File, string, error) { f, e := os.Open(root); return f, "getty", e }
	scan := func(v func(*tar.Header) (io.WriteCloser, error)) (FullResult, error) {
		_, e := v(&h)
		return FullResult{}, e
	}
	check := func() error {
		return workerCheckLocated(context.Background(), mount, scan, locate, -1, false, workerEntry)
	}
	if err := check(); err != nil {
		t.Fatal(err)
	}
	h.Linkname = "different"
	if err := check(); !errors.Is(err, ErrRestorePlan) {
		t.Fatalf("changed target accepted: %v", err)
	}
}

func TestWorkerReadbackNativeSymlinkModes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    byte
		archive int64
		raw     uint32
		want    bool
	}{
		{"keenetic-exact", tar.TypeSymlink, 0755, syscall.S_IFLNK | 0755, true},
		{"wsl-normalized", tar.TypeSymlink, 0755, syscall.S_IFLNK | 0777, true},
		{"keenetic-from-wsl", tar.TypeSymlink, 0777, syscall.S_IFLNK | 0755, true},
		{"wsl-exact", tar.TypeSymlink, 0777, syscall.S_IFLNK | 0777, true},
		{"other-exact-ordinary", tar.TypeSymlink, 0700, syscall.S_IFLNK | 0700, true},
		{"unexpected-link-mode", tar.TypeSymlink, 0777, syscall.S_IFLNK | 0644, false},
		{"wrong-type", tar.TypeSymlink, 0755, syscall.S_IFREG | 0755, false},
		{"wrong-type-normalized", tar.TypeSymlink, 0755, syscall.S_IFREG | 0777, false},
		{"special-link-bits", tar.TypeSymlink, 0755, syscall.S_IFLNK | 04755, false},
		{"special-archive-bits", tar.TypeSymlink, 04755, syscall.S_IFLNK | 0755, false},
		{"regular-exact", tar.TypeReg, 0755, syscall.S_IFREG | 0755, true},
		{"regular-mismatch", tar.TypeReg, 0755, syscall.S_IFREG | 0777, false},
		{"directory-mismatch", tar.TypeDir, 0755, syscall.S_IFDIR | 0777, false},
		{"hardlink-mismatch", tar.TypeLink, 0755, syscall.S_IFREG | 0777, false},
		{"fifo-mismatch", tar.TypeFifo, 0600, syscall.S_IFIFO | 0755, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := workerReadbackModeMatches(&tar.Header{Typeflag: tc.kind, Mode: tc.archive}, tc.raw); got != tc.want {
				t.Fatalf("mode check=%t, want %t", got, tc.want)
			}
		})
	}
}

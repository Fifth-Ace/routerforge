//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"golang.org/x/sys/unix"
)

func TestRFFReplacementWithoutOriginal(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root for numeric metadata")
	}
	for _, encrypted := range []bool{false, true} {
		mode := "plain"
		if encrypted {
			mode = "encrypted"
		}
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			source := t.TempDir()
			data := map[string]string{"initrc": "#!/bin/sh\n# fixture only\n", "etc/init.d/rc.unslung": "fixture startup", "lib/opkg/status": "Package: third-party\nStatus: install ok installed\n", "etc/third-party.conf": "value=42\n", "var/lib/third-party.db": "database fixture", "bin/third-party": "fixture executable"}
			for name, content := range data {
				p := filepath.Join(source, name)
				if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(p, []byte(content), 0755); e != nil {
					t.Fatal(e)
				}
				if e := os.Chmod(p, 0755); e != nil {
					t.Fatal(e)
				}
			}
			if e := os.Mkdir(filepath.Join(source, "lost+found"), 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.Mkdir(filepath.Join(source, "tmp"), 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(filepath.Join(source, "tmp", "volatile"), []byte("not restored"), 0600); e != nil {
				t.Fatal(e)
			}
			privileged := filepath.Join(source, "bin/busybox-fixture")
			if e := os.WriteFile(privileged, []byte("not executable fixture"), 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.Chmod(privileged, os.ModeSetuid|os.ModeSetgid|0755); e != nil {
				t.Fatal(e)
			}
			if e := os.Link(privileged, filepath.Join(source, "bin/busybox-link")); e != nil {
				t.Fatal(e)
			}
			if e := os.Chmod(filepath.Join(source, "var"), os.ModeSetgid|0755); e != nil {
				t.Fatal(e)
			}
			app := filepath.Join(source, "bin/third-party")
			if e := os.Chown(app, 123, 456); e != nil {
				t.Fatal(e)
			}
			if e := unix.Setxattr(app, "user.fixture", []byte("preserved"), 0); e != nil {
				t.Fatal(e)
			}
			when := time.Unix(1600000000, 123456789)
			if e := os.Chtimes(app, when, when); e != nil {
				t.Fatal(e)
			}
			if e := os.Link(app, filepath.Join(source, "lib/linked-app")); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink("../bin/third-party", filepath.Join(source, "lib/symlink-app")); e != nil {
				t.Fatal(e)
			}
			if e := unix.Mkfifo(filepath.Join(source, "var/fifo"), 0600); e != nil {
				t.Fatal(e)
			}
			// Capture an actual listening Unix socket. It is an omission record,
			// not an empty regular file. Preserve its parent and ordinary files.
			if e := os.Mkdir(filepath.Join(source, "var/run"), 0755); e != nil {
				t.Fatal(e)
			}
			// Linux inherits SGID from var when creating a child directory.
			// Keep that metadata in the fixture and verify it after recovery.
			if st, e := os.Stat(filepath.Join(source, "var/run")); e != nil || st.Mode() != (os.ModeDir|os.ModeSetgid|0755) {
				t.Fatal("runtime directory did not inherit SGID", st, e)
			}
			socketPath := filepath.Join(source, "var/run/service.sock")
			listener, e := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			listener.SetUnlinkOnClose(false)
			if e := os.WriteFile(filepath.Join(source, "var/run/ordinary.sock"), nil, 0600); e != nil {
				t.Fatal(e)
			}
			root, e := openRoot(source)
			if e != nil {
				t.Fatal(e)
			}
			budget := fb.Budget{Bytes: 64 << 20, Entries: 1024, Metadata: 8 << 20}
			key := strings.Repeat("ab", 32)
			archiveKey := ""
			if encrypted {
				archiveKey = key
			}
			var buf bytes.Buffer
			captured, e := captureRFF(ctx, root, &buf, archiveKey, fb.Options{Budget: budget, Exclude: []string{"opt/tmp"}}, nil, RFFOptions{Encrypted: encrypted})
			root.Close()
			if closeErr := listener.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if e != nil {
				t.Fatal(e)
			}
			archivePath := filepath.Join(t.TempDir(), "backup.rff")
			if e = os.WriteFile(archivePath, buf.Bytes(), 0600); e != nil {
				t.Fatal(e)
			}
			preview, e := InspectRFFReplacement(ctx, archivePath, "", archiveKey, nil)
			if e != nil || !preview.Initrc || !preview.RCUnslung || !preview.PackageDB || !preview.RecreateTmp || preview.PrivilegedEntries != 4 || preview.RuntimeSockets != 1 || preview.BlockerCount != 0 || preview.Archive.SHA256 != captured.SHA256 {
				t.Fatalf("archive inspection: %+v %v", preview, e)
			}

			if _, e = InspectRFFReplacement(ctx, archivePath, strings.Repeat("0", 64), archiveKey, nil); !errors.Is(e, ErrRestorePlan) {
				t.Fatalf("wrong inspection digest: %v", e)
			}

			// The original installation is physically absent from this fixture.
			if e = os.RemoveAll(source); e != nil {
				t.Fatal(e)
			}
			dst := t.TempDir()
			if e = os.Mkdir(filepath.Join(dst, "lost+found"), 0700); e != nil {
				t.Fatal(e)
			}
			d, e := os.Open(dst)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			mount, e := mountID(d)
			if e != nil {
				t.Fatal(e)
			}
			native, e := targetOfflineLostFound(d, mount)
			if e != nil {
				t.Fatal(e)
			}
			id := strings.Repeat("9", 32)
			wrapper := filepath.Join(dst, ".rff-recovery-"+id)
			stable := func() error { return nil }
			run := func(resume bool, digest, secret string, check func() error) (RFFWorkerResult, error) {
				return runRFFReplacement(ctx, d, bytes.NewReader(buf.Bytes()), id, digest, secret, "fixture-disk", budget, resume, check, nil)
			}
			if _, e = runRFFWorker(ctx, d, bytes.NewReader(buf.Bytes()), "stage", id, captured.SHA256, key, "fixture-disk", budget, stable, nil); !errors.Is(e, ErrOffline) {
				t.Fatalf("detached worker privilege policy changed: %v", e)
			}
			if _, e = os.Stat(wrapper); !os.IsNotExist(e) {
				t.Fatal("detached rejection wrote target", e)
			}
			if _, e = run(false, strings.Repeat("0", 64), key, stable); !errors.Is(e, ErrRestorePlan) {
				t.Fatalf("wrong digest: %v", e)
			}
			if encrypted {
				if _, e = run(false, captured.SHA256, strings.Repeat("0", 64), stable); e == nil {
					t.Fatal("wrong key accepted")
				}
			}
			if e = os.WriteFile(filepath.Join(dst, "foreign"), []byte("untouched"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = run(false, captured.SHA256, key, stable); e == nil {
				t.Fatal("nonempty target accepted")
			}
			if e = os.Remove(filepath.Join(dst, "foreign")); e != nil {
				t.Fatal(e)
			}
			// Interrupt after the first real rename, not merely before any write.
			stop := func() error {
				if _, e := os.Stat(filepath.Join(dst, "bin")); e == nil {
					return context.Canceled
				}
				return nil
			}
			if _, e = run(false, captured.SHA256, key, stop); !errors.Is(e, context.Canceled) {
				t.Fatalf("interruption: %v", e)
			}
			if _, e = os.Stat(filepath.Join(wrapper, "INSTALL")); e != nil {
				t.Fatal(e)
			}
			// A change in the split tree must prevent all subsequent promotion.
			restoredApp := filepath.Join(dst, "bin/third-party")
			if e = os.Chmod(restoredApp, 0700); e != nil {
				t.Fatal(e)
			}
			if _, e = run(true, captured.SHA256, key, stable); e == nil {
				t.Fatal("modified split tree accepted")
			}
			if e = os.Chmod(restoredApp, 0755); e != nil {
				t.Fatal(e)
			}
			// Interrupt cleanup after the COMPLETE journal is written.
			stopComplete := func() error {
				if _, e := os.Stat(filepath.Join(wrapper, "COMPLETE")); e == nil {
					return context.Canceled
				}
				return nil
			}
			if _, e = run(true, captured.SHA256, key, stopComplete); !errors.Is(e, context.Canceled) {
				t.Fatalf("cleanup interruption: %v", e)
			}
			result, e := run(true, captured.SHA256, key, stable)
			if e != nil || result.State != "replacement_prepared" || result.Archive.SHA256 != captured.SHA256 {
				t.Fatalf("resume: %+v %v", result, e)
			}
			if _, e = os.Stat(wrapper); !os.IsNotExist(e) {
				t.Fatal("journal leaked to installed root", e)
			}
			if n, e := targetOfflineLostFound(d, mount); e != nil || n != native {
				t.Fatal("native lost+found replaced", e)
			}
			for name, content := range data {
				raw, e := os.ReadFile(filepath.Join(dst, name))
				if e != nil || string(raw) != content {
					t.Fatalf("%s: %v", name, e)
				}
			}
			for _, name := range []string{"bin/busybox-fixture", "bin/busybox-link"} {
				st, e := os.Stat(filepath.Join(dst, name))
				if e != nil || st.Mode() != (os.ModeSetuid|os.ModeSetgid|0755) {
					t.Fatal("privileged mode changed", name, st, e)
				}
			}
			if st, e := os.Stat(filepath.Join(dst, "var")); e != nil || st.Mode() != (os.ModeDir|os.ModeSetgid|0755) {
				t.Fatal("SGID directory mode changed", st, e)
			}
			appInfo, e := os.Stat(restoredApp)
			if e != nil {
				t.Fatal(e)
			}
			linked, e := os.Stat(filepath.Join(dst, "lib/linked-app"))
			if e != nil || !os.SameFile(appInfo, linked) || !appInfo.ModTime().Equal(when) {
				t.Fatal("hardlink or mtime changed", e)
			}
			link, e := os.Readlink(filepath.Join(dst, "lib/symlink-app"))
			if e != nil || link != "../bin/third-party" {
				t.Fatal(link, e)
			}
			attr := make([]byte, 16)
			n, e := unix.Getxattr(restoredApp, "user.fixture", attr)
			if e != nil || string(attr[:n]) != "preserved" {
				t.Fatal("xattr changed", e)
			}
			info, e := os.Stat(filepath.Join(dst, "tmp"))
			if e != nil || info.Mode() != (os.ModeDir|os.ModeSticky|0777) {
				t.Fatal("tmp not regenerated", info, e)
			}
			if _, e = os.Stat(filepath.Join(dst, "tmp/volatile")); !os.IsNotExist(e) {
				t.Fatal("volatile data restored", e)
			}
			if st, e := os.Stat(filepath.Join(dst, "var/run")); e != nil || st.Mode() != (os.ModeDir|os.ModeSetgid|0755) {
				t.Fatal("inherited runtime directory SGID mode changed", st, e)
			}
			if _, e = os.Lstat(filepath.Join(dst, "var/run/service.sock")); !os.IsNotExist(e) {
				t.Fatal("runtime socket omission materialized", e)
			}
			if st, e := os.Stat(filepath.Join(dst, "var/run/ordinary.sock")); e != nil || !st.Mode().IsRegular() || st.Size() != 0 {
				t.Fatal("ordinary empty file with socket suffix not preserved", st, e)
			}
			if _, e = run(true, captured.SHA256, key, stable); e != nil {
				t.Fatal("completed verification", e)
			}
			foreignSocket := filepath.Join(dst, "var/run/service.sock")
			if e = os.WriteFile(foreignSocket, []byte("foreign"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = run(true, captured.SHA256, key, stable); e == nil {
				t.Fatal("foreign object at omitted socket path accepted")
			}
			if raw, e := os.ReadFile(foreignSocket); e != nil || string(raw) != "foreign" {
				t.Fatal("foreign object modified", e)
			}
			if e = os.Remove(foreignSocket); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(dst, "foreign"), []byte("do not delete"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = run(true, captured.SHA256, key, stable); e == nil {
				t.Fatal("foreign data accepted")
			}
			if raw, e := os.ReadFile(filepath.Join(dst, "foreign")); e != nil || string(raw) != "do not delete" {
				t.Fatal("foreign file changed", e)
			}
		})
	}
}

func TestRFFReplacementPrivilegedPolicy(t *testing.T) {
	for _, tc := range []struct {
		kind  byte
		mode  int64
		allow bool
	}{
		{tar.TypeReg, 04755, true}, {tar.TypeLink, 06755, true},
		{tar.TypeDir, 02750, true}, {tar.TypeDir, 04750, false},
		{tar.TypeSymlink, 04777, false}, {tar.TypeFifo, 02600, false},
	} {
		h := &tar.Header{Name: "opt/bin/fixture", Typeflag: tc.kind, Mode: tc.mode, ModTime: time.Unix(1600000000, 0), Linkname: "fixture"}
		if _, err := workerEntry(h); err == nil {
			t.Fatalf("detached policy accepted %+v", tc)
		}
		if keep, err := replacementEntry(h); (err == nil && keep) != tc.allow {
			t.Fatalf("replacement policy %+v: %v", tc, err)
		}
	}
	h := &tar.Header{Name: "opt", Typeflag: tar.TypeDir, Mode: 02755, ModTime: time.Unix(1600000000, 0)}
	if _, err := replacementEntry(h); err == nil {
		t.Fatal("privileged filesystem root accepted")
	}
}

func TestRFFReplacementReportsAllPolicyBlockers(t *testing.T) {
	ctx := context.Background()
	source := t.TempDir()
	// The normal CI job is unprivileged, while recovery acceptance runs as root.
	// Keep the archive root mode deterministic and assert its actual owner policy.
	if err := os.Chmod(source, 0755); err != nil {
		t.Fatal(err)
	}
	var sourceStat unix.Stat_t
	if err := unix.Stat(source, &sourceStat); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"first", "second"} {
		if err := os.Symlink("/etc/passwd", filepath.Join(source, n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "last"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := openRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var archive bytes.Buffer
	captured, err := captureRFF(ctx, root, &archive, "", fb.Options{Budget: fb.Budget{Bytes: 64 << 20, Entries: 1024, Metadata: 8 << 20}}, nil, RFFOptions{})
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "backup.rff")
	if err = os.WriteFile(name, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := InspectRFFReplacement(ctx, name, "", "", nil)
	want := map[string]string{
		"opt/first":  "unsafe symbolic link: " + ErrOffline.Error(),
		"opt/second": "unsafe symbolic link: " + ErrOffline.Error(),
	}
	if sourceStat.Uid != 0 {
		want["opt"] = ErrOffline.Error()
	}
	if !errors.Is(err, ErrOffline) || preview.Archive.SHA256 != captured.SHA256 || preview.BlockerCount != len(want) || len(preview.Blockers) != len(want) {
		t.Fatalf("complete metadata audit (source UID %d): %+v %v", sourceStat.Uid, preview, err)
	}
	for _, blocker := range preview.Blockers {
		reason, ok := want[blocker.Path]
		if !ok || blocker.Reason != reason {
			t.Fatalf("unexpected metadata blocker: %+v", blocker)
		}
		delete(want, blocker.Path)
	}
	if len(want) != 0 {
		t.Fatalf("missing metadata blockers: %v", want)
	}
	t.Logf("source UID %d: exact metadata blockers verified", sourceStat.Uid)
}

func TestRFFReplacementRuntimeSocketPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, why  string
		kind       byte
		size       int64
		skip, keep bool
	}{
		{"opt/var/run/service.sock", "socket", tar.TypeReg, 0, true, false},
		{"opt/var/run/routerforge.pid", "runtime-pid", tar.TypeReg, 0, true, false},
		{"opt/run/daemon", "socket", tar.TypeReg, 0, true, false},
		{"opt/var/run/ordinary.sock", "", tar.TypeReg, 0, false, true},
		{"opt/var/run/ordinary.sock", "socket", tar.TypeReg, 1, false, false},
		{"opt/var/run/service.sock", "socket", tar.TypeDir, 0, false, false},
		{"opt/var/run/../etc/config", "socket", tar.TypeReg, 0, false, false},
		{"opt/var/run/", "socket", tar.TypeReg, 0, false, false},
		{"opt/var/run", "socket", tar.TypeReg, 0, false, false},
		{"opt/var/runtime/service.sock", "socket", tar.TypeReg, 0, false, false},
		{"opt/etc/config", "socket", tar.TypeReg, 0, false, false},
		{"opt/var/run/other", "nested-mount", tar.TypeReg, 0, false, false},
	} {
		h := &tar.Header{Name: tc.name, Typeflag: tc.kind, Mode: 0600, Size: tc.size, ModTime: time.Unix(1600000000, 0)}
		if tc.why != "" {
			h.PAXRecords = map[string]string{"RF.omit": tc.why}
		}
		keep, err := replacementEntry(h)
		if (err == nil && !keep) != tc.skip || (err == nil && keep) != tc.keep {
			t.Fatalf("policy %+v: %v %v", tc, keep, err)
		}
		if tc.why == "socket" {
			if _, err := workerEntry(h); !errors.Is(err, ErrOffline) {
				t.Fatalf("detached policy changed: %+v %v", tc, err)
			}
		}
	}
}

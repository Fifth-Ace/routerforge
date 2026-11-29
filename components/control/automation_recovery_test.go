package main

import (
	so "github.com/Fifth-Ace/routerforge/internal/platform/serviceobserve"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRecoveryExecutableIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	d := t.TempDir()
	bin := filepath.Join(d, "nfqws2")
	if e := os.WriteFile(bin, []byte("fixture"), 0700); e != nil {
		t.Fatal(e)
	}
	st, e := recoverySafeExecutable(bin)
	if e != nil {
		t.Fatal(e)
	}
	proc := filepath.Join(d, "proc")
	if e = os.MkdirAll(filepath.Join(proc, "100"), 0700); e != nil {
		t.Fatal(e)
	}
	if got := recoveryProcessState(proc, []os.FileInfo{st}, "nfqws2"); got != "unknown" {
		t.Fatal("unreadable evidence: ", got)
	}
	background := filepath.Join(d, "background")
	if e = os.WriteFile(background, []byte("unrelated"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(filepath.Join(proc, "1"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(background, filepath.Join(proc, "1", "exe")); e != nil {
		t.Fatal(e)
	}
	if got := recoveryProcessState(proc, []os.FileInfo{st}, "nfqws2"); got != "stopped" {
		t.Fatal(got)
	}
	exe := filepath.Join(proc, "100", "exe")
	if e = os.Symlink(bin, exe); e != nil {
		t.Fatal(e)
	}
	if got := recoveryProcessState(proc, []os.FileInfo{st}, "nfqws2"); got != "running" {
		t.Fatal(got)
	}
	other := filepath.Join(d, "other", "nfqws2")
	if e = os.MkdirAll(filepath.Dir(other), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(other, []byte("other"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(exe); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(other, exe); e != nil {
		t.Fatal(e)
	}
	if got := recoveryProcessState(proc, []os.FileInfo{st}, "nfqws2"); got != "unknown" {
		t.Fatal(got)
	}
	if _, e = recoverySafeExecutable(exe); e == nil {
		t.Fatal("accepted symlink")
	}
	if e = os.Chmod(bin, 0777); e != nil {
		t.Fatal(e)
	}
	if _, e = recoverySafeExecutable(bin); e == nil {
		t.Fatal("accepted writable executable")
	}
}
func TestRecoveryFixedScope(t *testing.T) {
	for _, id := range []string{"S90routerforge", "S91routerforge-admin", "S99awg-manager", "S99dropbear", "S51nfqws2/../../bad"} {
		if so.RecoveryIntegration(id) != "" || len(recoveryBinaryPaths(id)) != 0 {
			t.Fatal(id)
		}
	}
	if so.RecoveryPlatform("linux", "arm64", "1.0.0") || so.RecoveryPlatform("linux", "mips", "1~dev.r1") || !so.RecoveryPlatform("linux", "arm64", "1~dev.r1") {
		t.Fatal("platform admission")
	}
	if o := observeAdminRecovery("S51nfqws2", true); o.State != "unknown" || o.Pin != "" {
		t.Fatal("watchdog conflict")
	}
}

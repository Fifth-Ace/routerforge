//go:build linux

package apptransaction

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestCoreUpdateReleasesPackageLocksWithServicesRunning(t *testing.T) {
	dir := t.TempDir()
	put := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	opt := filepath.Join(dir, "opt")
	put(filepath.Join(opt, "etc/routerforge/dns.enabled"), "")
	src, err := os.ReadFile("../../components/core/packaging/postinst")
	if err != nil {
		t.Fatal(err)
	}
	postinst := filepath.Join(dir, "postinst")
	put(postinst, strings.ReplaceAll(string(src), "/opt/", opt+"/"))
	services := []string{"S90routerforge", "S91routerforge-dns"}
	for _, name := range services {
		// Old init script with no cooperative lease handling.
		put(filepath.Join(opt, "etc/init.d", name), `#!/bin/sh
[ "$1" = start ] || exit 0
sleep 60 </dev/null >/dev/null 2>&1 &
printf '%s\n' "$!" > "$RF_TEST_PIDS/${0##*/}"
`)
	}

	lockDir := filepath.Join(dir, "transactions")
	if err := os.Mkdir(lockDir, 0700); err != nil {
		t.Fatal(err)
	}
	lease, err := AcquireMutationLease(lockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	opkgPath := filepath.Join(dir, "opkg.lock")
	opkgLock, err := os.OpenFile(opkgPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer opkgLock.Close()
	if err = syscall.Flock(int(opkgLock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	// exec(shell) models OPKG passing both live locks to the maintainer hook.
	// Keep the lease marker absent, as with a legacy invocation.
	cmd := exec.Command("sh", "-ec", `test -e /proc/$$/fd/3 && test -e /proc/$$/fd/4
exec sh "$1"`, "opkg-fixture", postinst)
	cmd.Env = append(os.Environ(), leaseEnv+"=", "RF_TEST_PIDS="+dir)
	cmd.ExtraFiles = []*os.File{lease, opkgLock}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("core postinst: %v: %s", err, out)
	}
	var children []int
	for _, name := range services {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid <= 1 {
			t.Errorf("bad service PID %q", data)
			continue
		}
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
		children = append(children, pid)
		for _, fd := range []int{3, 4} {
			target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%d", pid, fd))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: check FD %d: %v", name, fd, err)
			}
			// The dynamic loader can briefly reuse a closed descriptor number.
			lock := strings.TrimSuffix(target, " (deleted)")
			if lock == filepath.Join(lockDir, mutationLockName) || lock == opkgPath {
				t.Errorf("%s retained package lock on FD %d (%q)", name, fd, target)
			}
		}
	}
	if other, err := AcquireMutationLease(lockDir); !errors.Is(err, ErrBusy) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("owner lost exclusion before close: %v", err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	if err = opkgLock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := AcquireMutationLease(lockDir)
	if err != nil {
		t.Fatalf("next package mutation: %v", err)
	}
	defer next.Close()
	nextOPKG, err := os.OpenFile(opkgPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer nextOPKG.Close()
	if err = syscall.Flock(int(nextOPKG.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("next OPKG lock: %v", err)
	}
	for _, pid := range children {
		if err := syscall.Kill(pid, 0); err != nil {
			t.Errorf("service %d did not survive the next package lock acquisition: %v", pid, err)
		}
	}
}

//go:build linux

package universalbackup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/sys/unix"
)

func TestCurrentRestoreMountAliases(t *testing.T) {
	good := "10 1 8:2 / /tmp/mnt/test rw - ext4 /dev/sda2 rw\n11 1 8:2 / /opt rw - ext4 /dev/sda2 rw\n1 0 31:6 / / rw - squashfs /dev/root ro\n"
	for _, tc := range []struct {
		name, raw string
		ok        bool
	}{
		{"aliases", good, true}, {"nested", good + "12 11 0:5 / /opt/var/run rw - tmpfs tmpfs rw\n", false},
		{"foreign-root", good + "12 1 8:2 /etc /elsewhere rw - ext4 /dev/sda2 rw\n", false},
		{"overmount", good + "12 11 0:5 / /opt rw - tmpfs tmpfs rw\n", false},
		{"system-root", strings.ReplaceAll(good, "/tmp/mnt/test", "/"), false},
		{"wrong-fs", strings.ReplaceAll(good, "ext4", "vfat"), false},
		{"missing", strings.ReplaceAll(good, "11 1", "15 1"), false},
		{"escaped", strings.ReplaceAll(good, "/tmp/mnt/test", "/tmp/mnt/test\\040drive"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, e := currentRestoreMountAliases(strings.NewReader(tc.raw), "11", "8:2")
			if (e == nil) != tc.ok || tc.ok && len(a) != 2 {
				t.Fatal(a, e)
			}
		})
	}
}
func TestCurrentProcQuiescence(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "42")
	if e := os.MkdirAll(filepath.Join(p, "fd"), 0700); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(root, "volume")
	if e := os.WriteFile(target, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	var st unix.Stat_t
	if e := unix.Stat(target, &st); e != nil {
		t.Fatal(e)
	}
	dev := uint64(st.Dev)
	writeMaps := func(device string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(p, "maps"), []byte("1000-2000 r-xp 00000000 "+device+" 4 /sample\n"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	writeMaps("00:00")
	if e := currentProcQuiescent(root, 99, dev); e != nil {
		t.Fatal(e)
	}
	writeMaps(fmt.Sprintf("%x:%x", unix.Major(dev), unix.Minor(dev)))
	if e := currentProcQuiescent(root, 99, dev); e == nil {
		t.Fatal("mapped filesystem accepted")
	}
	writeMaps("00:00")
	link := filepath.Join(p, "fd", "7")
	if e := os.Symlink(target, link); e != nil {
		t.Fatal(e)
	}
	if e := currentProcQuiescent(root, 99, dev); e == nil {
		t.Fatal("open descriptor accepted")
	}
	if e := currentProcQuiescent(root, 42, dev); e != nil {
		t.Fatal("worker itself not excluded", e)
	}
	if e := os.Remove(link); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, filepath.Join(p, "exe")); e != nil {
		t.Fatal(e)
	}
	if e := currentProcQuiescent(root, 99, dev); e == nil {
		t.Fatal("running executable accepted")
	}
	if e := os.Remove(filepath.Join(p, "exe")); e != nil {
		t.Fatal(e)
	}
	if e := currentProcQuiescent(root, 99, dev); e != nil {
		t.Fatal(e)
	}
}

func TestCurrentProcDetectsRealOpenDescriptor(t *testing.T) {
	f, err := os.CreateTemp("/dev/shm", "rf-current-process-")
	if err != nil {
		t.Skipf("independent test filesystem unavailable: %v", err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	st, err := currentSwapStat(f)
	if err != nil {
		t.Fatal(err)
	}
	var shell unix.Stat_t
	if err := unix.Stat("/bin/sh", &shell); err != nil {
		t.Skipf("shell unavailable: %v", err)
	}
	if shell.Dev == st.Dev {
		t.Skip("fixture must reside on a separate filesystem")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd, err := safety.CommandContext(ctx, "/bin/sh", "-c", "read line")
	if err != nil {
		t.Fatal(err)
	}
	cmd.ExtraFiles = []*os.File{f}
	pipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	proc := filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid))
	used, inspectErr := currentProcOne(proc, uint64(st.Dev))
	closeErr := pipe.Close()
	waitErr := cmd.Wait()
	if inspectErr != nil || closeErr != nil {
		t.Fatal(inspectErr, closeErr)
	}
	// read returns status 1 when stdin is closed without a line.
	if exit, ok := waitErr.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("unexpected child exit: %v", waitErr)
	}
	if !used {
		t.Fatal("live process holding a descriptor was missed")
	}
	if used, err := currentProcOne(proc, uint64(st.Dev)); err != nil || used {
		t.Fatalf("exited process still reported as a writer: used=%v err=%v", used, err)
	}
}

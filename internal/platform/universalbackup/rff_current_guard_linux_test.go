//go:build linux

package universalbackup

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCurrentGuardOriginalSurvivesExchange(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	// Arm is idempotent and restores exactly the original inode on disarm.
	for _, r := range []*os.File{l.live, l.stage} {
		d, e := currentGuardDir(l, r)
		if e != nil {
			t.Fatal(e)
		}
		i, e := currentSwapInode(l, d, currentGuardPeer)
		if e != nil || i == 0 {
			t.Fatal(e)
		}
		if e = currentGuardDisarm(l, r); e != nil {
			t.Fatal(e)
		}
		j, e := currentSwapInode(l, d, currentGuardScript)
		if e != nil || i != j {
			t.Fatal("original inode lost", e)
		}
		if e = currentGuardDisarm(l, r); e != nil {
			t.Fatal(e)
		}
		if e = currentGuardArm(l, r); e != nil {
			t.Fatal(e)
		}
		if e = currentGuardArm(l, r); e != nil {
			t.Fatal(e)
		}
		d.Close()
	}
	if e = currentSwapPrepare(f, key); e != nil {
		t.Fatal(e)
	}
	if e = currentSwapResume(context.Background(), f, key, false, currentFixtureQuiescent, nil); e != nil {
		t.Fatal(e)
	}
	if e = currentGuardDisarm(l, l.live); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(root, "etc/init.d/rc.unslung"))
	if e != nil || string(b) != "#!/bin/sh\n# original "+filepath.Join(root, currentSwapWork, "opt")+"\n" {
		t.Fatal("new original not restored", string(b), e)
	}
}
func TestCurrentGuardPreparedPeerRecovery(t *testing.T) {
	_, f, _ := currentSwapFixture(t)
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	d, e := currentGuardDir(l, l.live)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	// Interrupted after the atomic disarm exchange but before peer removal.
	if e = unix.Renameat2(int(d.Fd()), currentGuardScript, int(d.Fd()), currentGuardPeer, unix.RENAME_EXCHANGE); e != nil {
		t.Fatal(e)
	}
	if e = d.Sync(); e != nil {
		t.Fatal(e)
	}
	if e = currentGuardArm(l, l.live); e != nil {
		t.Fatal(e)
	}
	if e = currentGuardBoth(l); e != nil {
		t.Fatal(e)
	}
	if e = unix.Renameat2(int(d.Fd()), currentGuardScript, int(d.Fd()), currentGuardPeer, unix.RENAME_EXCHANGE); e != nil {
		t.Fatal(e)
	}
	if e = d.Sync(); e != nil {
		t.Fatal(e)
	}
	if e = currentGuardDisarm(l, l.live); e != nil {
		t.Fatal(e)
	}
}
func TestCurrentGuardRejectsForeignPeer(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	if e = currentGuardDisarm(l, l.live); e != nil {
		t.Fatal(e)
	}
	peer := filepath.Join(root, "etc/init.d", currentGuardPeer)
	if e = os.Symlink("rc.unslung", peer); e != nil {
		t.Fatal(e)
	}
	if e = currentGuardArm(l, l.live); e == nil {
		t.Fatal("foreign peer accepted")
	}
	if e = currentSwapPrepare(f, key); e == nil {
		t.Fatal("unarmed boot anchor accepted")
	}
}

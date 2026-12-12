//go:build linux

package universalbackup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// The original script is never absent: the prepared guard and original are
// exchanged atomically in the same directory. This is internal machinery;
// do not arm the live guard until the independent boot worker is installed,
// verified and able to resume. The actual firmware initrc must be verified by
// the orchestrator, not inferred from the existence of rc.unslung.
const currentGuardScript = "rc.unslung"
const currentGuardPeer = ".rf-current-initrc-original"
const currentGuardMax = 128 << 10
const currentGuardBody = `#!/bin/sh
# RouterForge current-volume restore boot guard v1
case "${1:-start}" in
  start|stop) exec /opt/.rf-current-restore/worker --current-restore-boot "${1:-start}" "${2-}" ;;
  *) exit 1 ;;
esac
`

func currentGuardDir(l currentSwapLayout, root *os.File) (*os.File, error) {
	etc, e := currentSwapDir(l, root, "etc", false)
	if e != nil {
		return nil, e
	}
	defer etc.Close()
	return currentSwapDir(l, etc, "init.d", false)
}
func currentGuardRead(l currentSwapLayout, d *os.File, n string) ([]byte, error) {
	f, e := currentSwapOpen(d, n, unix.O_RDONLY|unix.O_NONBLOCK)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	s, e := currentSwapStat(f)
	m, me := currentSwapMount(f)
	if e != nil || me != nil || m != l.mount || uint64(s.Dev) != l.dev || s.Uid != 0 || s.Mode&unix.S_IFMT != unix.S_IFREG || s.Mode&07022 != 0 || s.Mode&0100 == 0 || s.Nlink != 1 || s.Size < 1 || s.Size > currentGuardMax {
		return nil, fmt.Errorf("unsafe startup script %q", n)
	}
	b, e := io.ReadAll(io.LimitReader(f, currentGuardMax+1))
	if e != nil || len(b) > currentGuardMax {
		return nil, fmt.Errorf("startup script read failed")
	}
	return b, nil
}
func currentGuardOriginal(b []byte) bool {
	return len(b) > 0 && !bytes.Equal(b, []byte(currentGuardBody)) && bytes.HasPrefix(b, []byte("#!/bin/sh")) && !bytes.Contains(b, []byte{0})
}
func currentGuardState(l currentSwapLayout, d *os.File) (armed, peer bool, err error) {
	a, e := currentGuardRead(l, d, currentGuardScript)
	if e != nil {
		return false, false, e
	}
	b, e := currentGuardRead(l, d, currentGuardPeer)
	if errors.Is(e, unix.ENOENT) {
		if !currentGuardOriginal(a) {
			return false, false, fmt.Errorf("missing original startup script")
		}
		return false, false, nil
	}
	if e != nil {
		return false, false, e
	}
	switch {
	case bytes.Equal(a, []byte(currentGuardBody)) && currentGuardOriginal(b):
		return true, true, nil
	case currentGuardOriginal(a) && bytes.Equal(b, []byte(currentGuardBody)):
		return false, true, nil
	default:
		return false, false, fmt.Errorf("unexpected startup script pair")
	}
}
func currentGuardWrite(l currentSwapLayout, d *os.File) error {
	// A temporary file may remain after a power loss, but never activates the
	// guard. Only the exact peer name participates in the atomic exchange.
	f, e := os.CreateTemp(fmt.Sprintf("/proc/self/fd/%d", d.Fd()), ".rf-guard-")
	if e != nil {
		return e
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, e = f.WriteString(currentGuardBody); e == nil {
		e = f.Chmod(0755)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = unix.Renameat2(unix.AT_FDCWD, temp, int(d.Fd()), currentGuardPeer, unix.RENAME_NOREPLACE); e != nil {
		return e
	}
	return d.Sync()
}
func currentGuardArm(l currentSwapLayout, root *os.File) error {
	d, e := currentGuardDir(l, root)
	if e != nil {
		return e
	}
	defer d.Close()
	armed, peer, e := currentGuardState(l, d)
	if e != nil {
		return e
	}
	if armed {
		return nil
	}
	if !peer {
		if e = currentGuardWrite(l, d); e != nil {
			return e
		}
	}
	if e = unix.Renameat2(int(d.Fd()), currentGuardScript, int(d.Fd()), currentGuardPeer, unix.RENAME_EXCHANGE); e != nil {
		return e
	}
	if e = d.Sync(); e != nil {
		return e
	}
	armed, _, e = currentGuardState(l, d)
	if e != nil || !armed {
		return fmt.Errorf("guard activation verification failed: %v", e)
	}
	return nil
}
func currentGuardDisarm(l currentSwapLayout, root *os.File) error {
	d, e := currentGuardDir(l, root)
	if e != nil {
		return e
	}
	defer d.Close()
	armed, peer, e := currentGuardState(l, d)
	if e != nil {
		return e
	}
	if armed {
		if e = unix.Renameat2(int(d.Fd()), currentGuardScript, int(d.Fd()), currentGuardPeer, unix.RENAME_EXCHANGE); e != nil {
			return e
		}
		if e = d.Sync(); e != nil {
			return e
		}
		peer = true
	}
	if peer {
		armed, peer, e = currentGuardState(l, d)
		if e != nil || armed || !peer {
			return fmt.Errorf("guard disarm verification failed: %v", e)
		}
		if e = unix.Unlinkat(int(d.Fd()), currentGuardPeer, 0); e != nil {
			return e
		}
		return d.Sync()
	}
	return nil
}
func currentGuardBoth(l currentSwapLayout) error {
	for _, root := range []*os.File{l.live, l.stage} {
		d, e := currentGuardDir(l, root)
		if e != nil {
			return e
		}
		armed, _, e := currentGuardState(l, d)
		d.Close()
		if e != nil || !armed {
			return fmt.Errorf("boot anchor not armed: %v", e)
		}
	}
	return nil
}

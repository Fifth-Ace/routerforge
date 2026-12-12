//go:build linux

package universalbackup

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// The current-volume restore must not infer the effective startup path from
// the presence of files. The orchestrator must obtain a bounded native
// running-config snapshot, never log it, and reject unsupported boot modes.
// This parser deliberately accepts only the confirmed explicit initrc form;
// it does not guess defaults or enable/disable chroot.
func currentBootContract(r io.Reader) error {
	limited := &io.LimitedReader{R: r, N: (2 << 20) + 1}
	s := bufio.NewScanner(limited)
	s.Buffer(make([]byte, 4096), 128<<10)
	count := 0
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) == 0 {
			continue
		}
		if len(f) >= 2 && f[0] == "opkg" && f[1] == "initrc" {
			count++
			if len(f) != 3 || (f[2] != "/opt/etc/init.d/rc.unslung" && f[2] != "\"/opt/etc/init.d/rc.unslung\"") {
				return fmt.Errorf("unsupported Entware startup path")
			}
		}
		if len(f) >= 2 && f[0] == "opkg" && f[1] == "chroot" {
			return fmt.Errorf("chroot startup is not supported by this restore contract")
		}
	}
	if e := s.Err(); e != nil || limited.N == 0 {
		return fmt.Errorf("unable to parse native startup contract")
	}
	if count != 1 {
		return fmt.Errorf("explicit unique Entware initrc not found")
	}
	return nil
}

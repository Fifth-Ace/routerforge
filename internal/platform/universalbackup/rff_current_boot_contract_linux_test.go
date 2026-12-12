//go:build linux

package universalbackup

import (
	"strings"
	"testing"
)

func TestCurrentBootContract(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		ok           bool
	}{
		{"explicit", "opkg disk sample\n opkg initrc /opt/etc/init.d/rc.unslung\n", true},
		{"quoted", "opkg initrc \"/opt/etc/init.d/rc.unslung\"\n", true},
		{"missing", "opkg disk sample\n", false},
		{"duplicate", "opkg initrc /opt/etc/init.d/rc.unslung\nopkg initrc /opt/etc/init.d/rc.unslung\n", false},
		{"different", "opkg initrc /opt/etc/initrc\n", false},
		{"chroot", "opkg initrc /opt/etc/init.d/rc.unslung\nopkg chroot\n", false},
		{"trailing", "opkg initrc /opt/etc/init.d/rc.unslung extra\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if e := currentBootContract(strings.NewReader(tc.config)); (e == nil) != tc.ok {
				t.Fatal(e)
			}
		})
	}
}

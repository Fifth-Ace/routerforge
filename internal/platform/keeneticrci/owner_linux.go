//go:build linux

package keeneticrci

import (
	"os"
	"syscall"
)

func ownedByProcess(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

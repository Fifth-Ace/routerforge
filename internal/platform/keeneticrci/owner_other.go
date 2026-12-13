//go:build !linux

package keeneticrci

import "os"

// Native RCI is only deployed on Linux/Entware. Keep other development builds
// portable; the production ownership check is in owner_linux.go.
func ownedByProcess(os.FileInfo) bool { return true }

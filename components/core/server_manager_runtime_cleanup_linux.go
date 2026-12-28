//go:build linux

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	serverManagerSocketPath = "/opt/var/run/routerforge-server-manager.sock"
	serverManagerPIDPath    = "/opt/var/run/routerforge-server-manager.pid"
)

// prepareLegacyServerManagerUpgrade runs before OPKG invokes the previous
// package's prerm. Older Server Manager packages fail on a stale socket even
// when the daemon is already stopped. We remove only a proven-stale endpoint:
// A running daemon is left to OPKG's normal lifecycle. Cleanup is attempted
// only after pidof proves that no daemon exists and a socket connect fails.
func prepareLegacyServerManagerUpgrade(pkg string, args []string) error {
	if pkg != "routerforge-server-manager" || len(args) == 0 {
		return nil
	}
	pidof, err := exec.LookPath("pidof")
	if err != nil {
		return fmt.Errorf("server-manager lifecycle probe unavailable: %w", err)
	}
	return cleanStaleServerManagerRuntime(pidof, serverManagerSocketPath, serverManagerPIDPath)
}

func cleanStaleServerManagerRuntime(pidof, socket, pidPath string) error {
	cmd := exec.Command(pidof, "routerforge-server-manager")
	output, err := cmd.CombinedOutput()
	if err == nil && strings.TrimSpace(string(output)) != "" {
		// The live service owns its normal prerm/stop sequence. Do not preempt
		// it or reject an otherwise valid update here.
		return nil
	}
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return fmt.Errorf("server-manager process probe failed: %w", err)
		}
	} else {
		return errors.New("server-manager process probe returned an ambiguous result")
	}

	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return removeStalePID(pidPath)
	}
	if err != nil {
		return fmt.Errorf("server-manager socket probe failed: %w", err)
	}
	if info.Mode()&os.ModeSocket == 0 || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("server-manager socket path is not a Unix socket")
	}

	dialer := net.Dialer{Timeout: 500 * time.Millisecond}
	conn, dialErr := dialer.Dial("unix", socket)
	if dialErr == nil {
		_ = conn.Close()
		return errors.New("server-manager socket is still in use")
	}
	var opErr *net.OpError
	if !errors.Is(dialErr, os.ErrNotExist) && (!errors.As(dialErr, &opErr) || !errors.Is(opErr.Err, syscall.ECONNREFUSED)) {
		return fmt.Errorf("server-manager socket use probe failed: %w", dialErr)
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale server-manager socket: %w", err)
	}
	return removeStalePID(pidPath)
}

func removeStalePID(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("server-manager pid probe failed: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || filepath.Clean(path) != serverManagerPIDPath && filepath.Base(path) != "server-manager.pid" {
		return errors.New("server-manager pid path is unsafe")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale server-manager pid: %w", err)
	}
	return nil
}

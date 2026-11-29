//go:build linux

package apptransaction

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const opkgLockDiagnostic = "* opkg_conf_load: Could not lock /opt/tmp/opkg.lock: Resource temporarily unavailable."
const opkgLockRetries = 6
const opkgLockBudget = 30 * time.Second
const opkgLockPause = time.Second

// Only OPKG's exact initialization refusal is eligible. Output from an
// unpack/configure/script failure (even one containing a lock message) is not.
func opkgLockRefusal(err error, output string) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 255 || len(output) > 4096 {
		return false
	}
	header, diagnostic := false, false
	for _, raw := range strings.Split(output, "\n") {
		switch strings.TrimSpace(raw) {
		case "":
		case "Collected errors:":
			header = true
		case opkgLockDiagnostic:
			diagnostic = true
		default:
			return false
		}
	}
	return header && diagnostic
}

// Keep the original direct file descriptors. A pipe/tee can hang if a service
// started by postinst retains a writer. The detached worker already writes both
// streams to the same private regular file. If that evidence cannot be read
// reliably, refuse automatic retry rather than guessing from the exit code.
func runOPKGInstallCommand(cmd *exec.Cmd, stdout, stderr *os.File) (bool, error) {
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var reader *os.File
	var start int64
	if out, err := stdout.Stat(); err == nil && out.Mode().IsRegular() && out.Mode().Perm()&0077 == 0 {
		if other, e := stderr.Stat(); e == nil && os.SameFile(out, other) {
			if offset, e := stdout.Seek(0, io.SeekCurrent); e == nil && offset == out.Size() {
				if f, e := os.Open(fmt.Sprintf("/proc/self/fd/%d", stdout.Fd())); e == nil {
					if st, e := f.Stat(); e == nil && os.SameFile(st, out) && st.Size() == offset {
						reader, start = f, offset
						defer reader.Close()
					} else {
						_ = f.Close()
					}
				}
			}
		}
	}
	err := cmd.Run()
	if err == nil || reader == nil {
		return false, err
	}
	st, e := reader.Stat()
	if e != nil || st.Size() <= start || st.Size()-start > 4096 {
		return false, err
	}
	b, e := io.ReadAll(io.NewSectionReader(reader, start, st.Size()-start))
	if e != nil || int64(len(b)) != st.Size()-start {
		return false, err
	}
	return opkgLockRefusal(err, string(b)), err
}

// The deadline bounds admission/wait/readback, never a running mutation.
// Once any real/ambiguous failure occurs, return it without another attempt.
func retryOPKGLock(ctx context.Context, name string, budget, pause time.Duration, retries int, attempt func() (bool, error), recheck func(context.Context) error) error {
	busy, err := attempt()
	if err == nil || !busy {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	for n := 1; n <= retries; n++ {
		if e := waitCtx.Err(); e != nil {
			return fmt.Errorf("opkg lock wait ended: %w", e)
		}
		fmt.Printf("OPKG_LOCK_WAIT %s retry=%d/%d\n", name, n, retries)
		timer := time.NewTimer(pause)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return fmt.Errorf("opkg lock wait ended: %w", waitCtx.Err())
		case <-timer.C:
		}
		if e := recheck(waitCtx); e != nil {
			return fmt.Errorf("opkg lock retry admission: %w", e)
		}
		if e := waitCtx.Err(); e != nil {
			return fmt.Errorf("opkg lock wait ended: %w", e)
		}
		fmt.Printf("OPKG_LOCK_RETRY %s retry=%d/%d\n", name, n, retries)
		busy, err = attempt()
		if err == nil || !busy {
			return err
		}
	}
	return fmt.Errorf("opkg lock remained busy after %d retries: %w", retries, err)
}

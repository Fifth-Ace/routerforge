//go:build linux

package apptransaction

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
)

var errPackageFinalization = errors.New("OPKG install succeeded, transaction finalization failed")

// VerifiedOPKG is an update-only adapter. It does not expose an HTTP endpoint
// or start a worker. The integrating caller must hold the global lease for the
// entire transaction and provide module-specific lifecycle verification.
// A numerical downgrade is allowed only for a frozen official channel transition.
// No forced reinstall, removal or automatic repair is allowed.
type VerifiedOPKG struct {
	*Staging
	lease      *os.File
	lockDir    string
	executable string
	lifecycle  func(context.Context, Package) error
}

func NewVerifiedOPKG(staging *Staging, lockDir string, lease *os.File, lifecycle func(context.Context, Package) error) (*VerifiedOPKG, error) {
	return newVerifiedOPKG(staging, lockDir, lease, "/opt/bin/opkg", lifecycle)
}

func newVerifiedOPKG(staging *Staging, lockDir string, lease *os.File, executable string, lifecycle func(context.Context, Package) error) (*VerifiedOPKG, error) {
	if staging == nil || lease == nil || lifecycle == nil || !filepath.IsAbs(executable) || filepath.Clean(executable) != executable {
		return nil, errors.New("invalid opkg adapter")
	}
	a := &VerifiedOPKG{staging, lease, lockDir, executable, lifecycle}
	if err := a.checkLease(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *VerifiedOPKG) checkLease() error {
	s, err := Open(a.lockDir)
	if err != nil {
		return err
	}
	st, err := a.lease.Stat()
	if err != nil || !privateRegular(st) {
		return errors.New("invalid mutation lease")
	}
	path, err := os.Lstat(filepath.Join(s.dir, mutationLockName))
	if err != nil || !privateRegular(path) || !os.SameFile(st, path) {
		return errors.New("mutation lease identity mismatch")
	}
	if err = syscall.Flock(int(a.lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	return nil
}

// Limit captured diagnostics without blocking a child that writes more.
type opkgOutput struct {
	data     []byte
	overflow bool
}

func (b *opkgOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := (128 << 10) - len(b.data)
	if n > remaining {
		b.overflow = true
		p = p[:remaining]
	}
	b.data = append(b.data, p...)
	return n, nil
}

// status is read-only and bounded. The mutation itself is deliberately NOT
// killed by HTTP cancellation or a deadline. A stuck opkg must remain visible
// and keep the lease; recovery is a separate, explicit operator action.
func (a *VerifiedOPKG) status(ctx context.Context, p Package) (string, error) {
	return readInstalledReleaseVersion(ctx, a.executable, p.Name, a.target)
}

func readInstalledDevVersion(ctx context.Context, executable, name string) (string, error) {
	return readInstalledReleaseVersion(ctx, executable, name, "aarch64-3.10")
}

func readInstalledReleaseVersion(ctx context.Context, executable, name, target string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for attempt := 0; ; attempt++ {
		cmd, err := safety.CommandContext(ctx, executable, "status", name)
		if err != nil {
			return "", err
		}
		var out opkgOutput
		var diagnostic opkgOutput
		cmd.Stdout = &out
		cmd.Stderr = io.MultiWriter(os.Stderr, &diagnostic)
		err = cmd.Run()
		if err == nil {
			if out.overflow {
				return "", errors.New("opkg status output exceeds limit")
			}
			return installedReleaseVersion(string(out.data), name, target)
		}
		// A freshly restarted Core may query OPKG at the same time. Only retry
		// the read-only status command, never install or a malformed result.
		busy := bytes.Contains(diagnostic.data, []byte("Could not lock")) && bytes.Contains(diagnostic.data, []byte("Resource temporarily unavailable"))
		if !busy || attempt >= 7 {
			return "", fmt.Errorf("opkg status %s: %w", name, err)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 200 * time.Millisecond):
		}
	}
}

func installedDevVersion(raw, name string) (string, error) {
	return installedReleaseVersion(raw, name, "aarch64-3.10")
}

func installedReleaseVersion(raw, name, target string) (string, error) {
	if !ReleasePlanTargetSupported("beta", target) {
		return "", errors.New("invalid installed package target")
	}
	var version string
	matches := 0
	for _, block := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n") {
		fields := map[string]string{}
		duplicate := false
		for _, line := range strings.Split(block, "\n") {
			key, value, ok := strings.Cut(line, ": ")
			if !ok {
				continue
			}
			switch key {
			case "Package", "Version", "Architecture", "Status":
				if _, ok := fields[key]; ok {
					duplicate = true
				}
				fields[key] = strings.TrimSpace(value)
			}
		}
		if fields["Package"] != name {
			continue
		}
		matches++
		if duplicate || fields["Architecture"] != target || fields["Status"] != "install user installed" {
			return "", errors.New("package is not normally installed for the target architecture")
		}
		version = fields["Version"]
	}
	if matches != 1 || version == "" {
		return "", errors.New("missing or ambiguous installed package")
	}
	return version, nil
}
func (a *VerifiedOPKG) Prepare(ctx context.Context, p Package) error {
	if err := a.checkLease(); err != nil {
		return err
	}
	if _, err := a.path(p); err != nil {
		return err
	}
	current, err := a.status(ctx, p)
	if err != nil {
		return err
	}
	if _, err = admittedReleaseUpgrade(a.channel, current, p.Version, a.downgradeFrom[p.Name]); err != nil {
		return err
	}
	return a.Staging.Prepare(ctx, p)
}

// The existing install timing includes status, hashing, OPKG and the FD audit.
// Report each separately without changing timeouts or the mutation contract.
func opkgInstallStage(name, stage string, started time.Time, err error) {
	fmt.Printf("RF_APP_OPKG_STAGE: package=%s stage=%s elapsed_ms=%d ok=%t\n", name, stage, time.Since(started).Milliseconds(), err == nil)
}

func (a *VerifiedOPKG) Install(ctx context.Context, p Package) error {
	if err := a.checkLease(); err != nil {
		return err
	}
	path, err := a.path(p)
	if err != nil {
		return err
	}
	started := time.Now()
	current, err := a.status(ctx, p)
	opkgInstallStage(p.Name, "status", started, err)
	if err != nil {
		return err
	}
	forceDowngrade, err := admittedReleaseUpgrade(a.channel, current, p.Version, a.downgradeFrom[p.Name])
	if err != nil {
		return err
	}
	started = time.Now()
	f, err := a.OpenVerified(p)
	opkgInstallStage(p.Name, "staged_rehash", started, err)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	actual, err := os.Lstat(path)
	if err != nil || !os.SameFile(st, actual) {
		return errors.New("staged path identity mismatch")
	}
	if current == p.Version {
		return nil
	} // Verify still runs; never force-reinstall.
	// The private staging directory protects the pathname against unprivileged
	// replacement. Root is trusted. Keep the cooperative lease in the child as
	// well: if the worker dies, opkg retains it until its last inherited copy
	// closes. Hardware acceptance must check lifecycle scripts for FD leaks.
	intent := ""
	if p.Name == "routerforge-profiling" {
		intent, err = recordProfilingIntent(a.store, p, current, profilingMarkerPath, uint32(os.Geteuid()))
		if err != nil {
			return err
		}
	}
	attempt := func() (bool, error) {
		cmd, e := safety.CommandContext(context.Background(), a.executable, ReleaseInstallArgs(forceDowngrade, path)...)
		if e != nil {
			return false, e
		}
		cmd.Env, e = executionEnvironment(cmd.Environ(), intent)
		if e != nil {
			return false, e
		}
		cmd.ExtraFiles = []*os.File{a.lease}
		began := time.Now()
		busy, runErr := runOPKGInstallCommand(cmd, os.Stdout, os.Stderr)
		opkgInstallStage(p.Name, "opkg_command", began, runErr)
		return busy, runErr
	}
	recheck := func(waitCtx context.Context) error {
		if e := a.checkLease(); e != nil {
			return e
		}
		v, e := a.status(waitCtx, p)
		if e != nil {
			return e
		}
		if v != current {
			return errors.New("installed version changed during lock wait")
		}
		// Rehash the staged file and recheck the same inode before every
		// admitted retry. Never download, force-reinstall or change the plan.
		verified, e := a.OpenVerified(p)
		if e != nil {
			return e
		}
		defer verified.Close()
		fresh, e := verified.Stat()
		if e != nil {
			return e
		}
		actual, e := os.Lstat(path)
		if e != nil || !os.SameFile(st, fresh) || !os.SameFile(fresh, actual) {
			return errors.New("staged path identity changed during lock wait")
		}
		return waitCtx.Err()
	}
	if err = retryOPKGLock(ctx, p.Name, opkgLockBudget, opkgLockPause, opkgLockRetries, attempt, recheck); err != nil {
		return fmt.Errorf("opkg install %s: %w", p.Name, err)
	}
	// Only the fixed device adapter scans real process descriptors; fixture
	// executables in tests exercise the observer separately. A holder or an
	// ambiguous observation is a recovery-required result, never an unlock.
	if a.executable == "/opt/bin/opkg" {
		started = time.Now()
		pid, auditErr := foreignLeaseHolder("/proc", a.lease, uint32(os.Geteuid()), os.Getpid())
		if auditErr == nil && pid != 0 {
			auditErr = fmt.Errorf("foreign lease descriptor remains in PID %d", pid)
		}
		opkgInstallStage(p.Name, "lease_audit", started, auditErr)
		if auditErr != nil {
			return fmt.Errorf("%w: lease descriptor audit: %w", errPackageFinalization, auditErr)
		}
	}
	return nil
}
func (a *VerifiedOPKG) Verify(ctx context.Context, p Package) error {
	if err := a.checkLease(); err != nil {
		return err
	}
	if _, err := a.path(p); err != nil {
		return err
	}
	v, err := a.status(ctx, p)
	if err != nil {
		return err
	}
	if v != p.Version {
		return fmt.Errorf("installed version mismatch: %s", p.Name)
	}
	return a.lifecycle(ctx, p)
}

//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/sys/unix"
)

// Only the mandatory control plane has a hard-coded health contract.
// Other Entware scripts are discovered from the actual startup tree.
var currentServiceBinaries = map[string][]string{
	"S51dropbear":          {"/opt/sbin/dropbear", "/opt/bin/dropbear"},
	"S90routerforge":       {"/opt/bin/routerforge"},
	"S91routerforge-admin": {"/opt/bin/routerforge-admin"},
}

type currentServiceSpec struct {
	Name     string
	Standard bool
}

func currentServiceRequired(name string) bool {
	return name == "S90routerforge" || name == "S91routerforge-admin"
}

// Resolve a startup symlink against the *pinned* tree. Absolute /opt links
// in an archive must refer to the staged tree, not the live installation.
// Every traversed directory is checked for mount identity and safe ownership.
const currentStartupOwnerReceipt = "startup-owner-normalization.json"

type currentStartupOwnerChange struct {
	Path        string `json:"path"`
	PreviousUID uint32 `json:"previous_uid"`
	GID         uint32 `json:"gid"`
}

// A native filesystem can report ENOTSUP for an absent ACL namespace.
// A successful, bounded enumeration using the existing RFF read-back policy
// is required before accepting that response. Do not equate inaccessible
// attributes, failed enumeration, or present privilege attributes with absence.
func currentStartupOwnerAttrs(f *os.File, list func(string, bool) (map[string][]byte, error), get func(int, string, []byte) (int, error)) (map[string][]byte, error) {
	attrs, err := list(fdPath(f), false)
	if err != nil {
		return nil, fmt.Errorf("startup ownership normalization: extended attribute inventory failed (%v): %w", err, ErrOffline)
	}
	for name := range attrs {
		if !strings.HasPrefix(name, "user.") {
			return nil, fmt.Errorf("startup ownership normalization: unsupported extended attribute %q: %w", name, ErrOffline)
		}
	}
	for _, name := range []string{"system.posix_acl_access", "security.capability"} {
		n, err := get(int(f.Fd()), name, nil)
		if n <= 0 && (errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EOPNOTSUPP)) {
			continue
		}
		if err == nil {
			return nil, fmt.Errorf("startup ownership normalization: extended access attribute %s present (%d bytes): %w", name, n, ErrOffline)
		}
		return nil, fmt.Errorf("startup ownership normalization: extended access attribute %s unreadable (%v): %w", name, err, ErrOffline)
	}
	return attrs, nil
}

// Only the freshly extracted private stage may be repaired. The original
// live tree, boot guard, control scripts, links and linked inodes are never
// normalized. A restored root-executed file must not remain writable by a
// non-root owner. This is a declared metadata exception to exact recovery.
type currentStartupWriteError struct{ error }

func (e currentStartupWriteError) Unwrap() error { return e.error }

func currentNormalizeStartupOwner(f *os.File, st unix.Stat_t) error {
	if st.Uid == 0 || st.Nlink != 1 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07022 != 0 || st.Mode&0100 == 0 || st.Size < 1 {
		return ErrOffline
	}
	attrs, err := currentStartupOwnerAttrs(f, workerReadAttrs, unix.Fgetxattr)
	if err != nil {
		return err
	}
	if err := unix.Fchown(int(f.Fd()), 0, -1); err != nil {
		return currentStartupWriteError{err}
	}
	if err := f.Sync(); err != nil {
		return currentStartupWriteError{err}
	}
	after, err := currentSwapStat(f)
	if err != nil || after.Uid != 0 || after.Gid != st.Gid || after.Dev != st.Dev || after.Ino != st.Ino || after.Mode != st.Mode || after.Nlink != st.Nlink || after.Size != st.Size || after.Mtim != st.Mtim {
		return currentStartupWriteError{fmt.Errorf("startup ownership normalization read-back: %w", ErrOffline)}
	}
	afterAttrs, err := currentStartupOwnerAttrs(f, workerReadAttrs, unix.Fgetxattr)
	if err != nil {
		return currentStartupWriteError{err}
	}
	if !maps.EqualFunc(attrs, afterAttrs, bytes.Equal) {
		return currentStartupWriteError{fmt.Errorf("startup ownership normalization: extended attributes changed: %w", ErrOffline)}
	}
	return nil
}

func currentServiceFile(l currentSwapLayout, root *os.File, name string, changes *[]currentStartupOwnerChange) (*os.File, error) {
	if changes != nil && root != l.stage {
		return nil, ErrOffline
	}
	linked := false
	pending := strings.Split(name, "/")
	resolved := []string{}
	for steps := 0; len(pending) > 0 && steps < 512; steps++ {
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if len(resolved) == 0 {
				return nil, fmt.Errorf("startup link escapes volume: %w", ErrOffline)
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		if len(part) > 255 || strings.ContainsAny(part, "\\\x00\r\n") {
			return nil, fmt.Errorf("invalid startup path component %q: %w", part, ErrOffline)
		}
		parent, err := os.Open(fdPath(root))
		if err != nil {
			return nil, err
		}
		for _, d := range resolved {
			next, e := currentSwapDir(l, parent, d, false)
			parent.Close()
			if e != nil {
				return nil, fmt.Errorf("startup parent %q: %w", d, e)
			}
			parent = next
		}
		f, err := currentSwapOpen(parent, part, unix.O_PATH)
		if err != nil {
			parent.Close()
			return nil, fmt.Errorf("open startup component %q: %w", part, err)
		}
		st, err := currentSwapStat(f)
		mount, me := currentSwapMount(f)
		if err != nil || me != nil || mount != l.mount || uint64(st.Dev) != l.dev {
			parent.Close()
			f.Close()
			return nil, fmt.Errorf("startup component %q: identity/ownership rejected (uid=%d mode=%#o size=%d): %w", part, st.Uid, st.Mode, st.Size, ErrOffline)
		}
		if st.Uid != 0 && (changes == nil || linked || len(pending) != 0 || currentServiceRequired(strings.TrimPrefix(name, "etc/init.d/")) || st.Mode&unix.S_IFMT != unix.S_IFREG) {
			parent.Close()
			f.Close()
			return nil, fmt.Errorf("startup component %q: unsafe non-root owner (uid=%d mode=%#o): %w", part, st.Uid, st.Mode, ErrOffline)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			linked = true
			var buf [4097]byte
			n, e := unix.Readlinkat(int(parent.Fd()), part, buf[:])
			parent.Close()
			f.Close()
			if e != nil || n < 1 || n >= len(buf) {
				return nil, fmt.Errorf("invalid startup symlink %q: %w", part, ErrOffline)
			}
			target := string(buf[:n])
			if strings.HasPrefix(target, "/") {
				if !strings.HasPrefix(target, "/opt/") {
					return nil, fmt.Errorf("startup symlink %q points outside /opt (%q): %w", part, target, ErrOffline)
				}
				target = strings.TrimPrefix(target, "/opt/")
				resolved = nil
			}
			pending = append(strings.Split(target, "/"), pending...)
			if len(pending) > 256 {
				return nil, ErrLimit
			}
			continue
		}
		parent.Close()
		if len(pending) > 0 {
			f.Close()
			if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 {
				return nil, fmt.Errorf("unsafe startup parent %q (uid=%d mode=%#o): %w", part, st.Uid, st.Mode, ErrOffline)
			}
			resolved = append(resolved, part)
			continue
		}
		// A third-party executable may legitimately be larger than the boot
		// guard. Its complete content is covered by the RFF seal; inventory
		// only needs bounded inspection for the optional rc.func contract.
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07022 != 0 || st.Mode&0100 == 0 || st.Size < 1 {
			f.Close()
			return nil, fmt.Errorf("startup target %q: expected nonempty root-owned executable regular file without group/other writes or special bits (uid=%d mode=%#o size=%d): %w", part, st.Uid, st.Mode, st.Size, ErrOffline)
		}
		read, err := os.Open(fdPath(f))
		f.Close()
		if err != nil {
			return nil, err
		}
		if st.Uid != 0 {
			pinned, e := currentSwapStat(read)
			if e != nil || pinned.Dev != st.Dev || pinned.Ino != st.Ino || pinned.Uid != st.Uid || pinned.Gid != st.Gid || pinned.Mode != st.Mode || pinned.Nlink != st.Nlink || pinned.Size != st.Size || pinned.Mtim != st.Mtim {
				read.Close()
				return nil, ErrOffline
			}
			if e = currentNormalizeStartupOwner(read, st); e != nil {
				read.Close()
				return nil, fmt.Errorf("startup component %q (uid=%d): %w", part, st.Uid, e)
			}
			*changes = append(*changes, currentStartupOwnerChange{name, st.Uid, st.Gid})
		}
		return read, nil
	}
	return nil, fmt.Errorf("startup symlink resolution exhausted: %w", ErrOffline)
}

func currentStandardInit(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		switch strings.TrimSpace(line) {
		case ". /opt/etc/init.d/rc.func", "source /opt/etc/init.d/rc.func":
			return true
		}
	}
	return false
}

func currentServiceInventory(l currentSwapLayout, root *os.File) ([]currentServiceSpec, error) {
	return currentServiceInventoryMode(l, root, nil)
}

func currentNormalizeStagedStartup(l currentSwapLayout, key []byte) error {
	changes := []currentStartupOwnerChange{}
	if len(key) != 32 {
		return ErrOffline
	}
	var skipped []error
	if _, err := currentServiceInventoryWithWarnings(l, l.stage, &changes, &skipped); err != nil {
		return err
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return currentSwapSave(l.work, currentStartupOwnerReceipt, key, changes)
}

func currentServiceInventoryMode(l currentSwapLayout, root *os.File, changes *[]currentStartupOwnerChange) ([]currentServiceSpec, error) {
	return currentServiceInventoryWithWarnings(l, root, changes, nil)
}

func currentServiceInventoryForRestore(l currentSwapLayout, root *os.File) ([]currentServiceSpec, []error, error) {
	var skipped []error
	scripts, err := currentServiceInventoryWithWarnings(l, root, nil, &skipped)
	return scripts, skipped, err
}

func currentServiceInventoryWithWarnings(l currentSwapLayout, root *os.File, changes *[]currentStartupOwnerChange, skipped *[]error) ([]currentServiceSpec, error) {
	if changes != nil && root != l.stage {
		return nil, ErrOffline
	}
	dir, err := currentGuardDir(l, root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var scripts []currentServiceSpec
	var issues []error
	issueCount := 0
	record := func(name string, err error) {
		var writeErr currentStartupWriteError
		if skipped != nil && !currentServiceRequired(name) && !errors.As(err, &writeErr) && !errors.Is(err, unix.EIO) && !errors.Is(err, unix.ENOSPC) && !errors.Is(err, unix.EROFS) {
			*skipped = append(*skipped, fmt.Errorf("optional startup skipped: %s: %w", name, err))
			return
		}
		issueCount++
		if len(issues) < 16 {
			issues = append(issues, err)
		}
	}
	count := 0
	var walk func(*os.File, string, int) error
	walk = func(d *os.File, rel string, depth int) error {
		if depth > 32 {
			return ErrLimit
		}
		names, err := currentSwapNames(d)
		if err != nil {
			return err
		}
		for _, name := range names {
			count++
			if count > 4096 {
				return ErrLimit
			}
			f, err := currentSwapOpen(d, name, unix.O_PATH)
			if err != nil {
				return err
			}
			st, err := currentSwapStat(f)
			mount, me := currentSwapMount(f)
			f.Close()
			if err != nil || me != nil || mount != l.mount || uint64(st.Dev) != l.dev {
				return ErrOffline
			}
			relative := filepath.Join(rel, name)
			if st.Mode&unix.S_IFMT == unix.S_IFDIR {
				if strings.HasPrefix(name, "S") && st.Mode&0100 != 0 {
					record(relative, fmt.Errorf("invalid startup directory %q: %w", relative, ErrOffline))
					continue
				}
				next, e := currentSwapDir(l, d, name, false)
				if e != nil {
					record(relative, fmt.Errorf("startup directory %q: %w", relative, e))
					continue
				}
				e = walk(next, relative, depth+1)
				next.Close()
				if e != nil {
					return e
				}
				continue
			}
			if !strings.HasPrefix(name, "S") || st.Mode&0100 == 0 {
				continue
			}
			if strings.ContainsAny(relative, "\\\x00\r\n\t ") {
				record(relative, fmt.Errorf("unsafe startup name %q: %w", relative, ErrOffline))
				continue
			}
			script, e := currentServiceFile(l, root, "etc/init.d/"+relative, changes)
			if e != nil {
				record(relative, fmt.Errorf("unsafe startup script %q: %w", relative, e))
				continue
			}
			body, e := io.ReadAll(io.LimitReader(script, currentGuardMax+1))
			script.Close()
			if e != nil {
				record(relative, fmt.Errorf("read startup script %q: %w", relative, e))
				continue
			}
			if len(body) > currentGuardMax && currentServiceRequired(relative) {
				record(relative, fmt.Errorf("required control script %q exceeds inspection limit: %w", relative, ErrOffline))
				continue
			}
			// No classification based on a truncated script. Larger third-party
			// services still run normally; health remains unverified unless a
			// separate native health contract applies.
			standard := len(body) <= currentGuardMax && currentStandardInit(string(body))
			scripts = append(scripts, currentServiceSpec{relative, standard})
		}
		return nil
	}
	if err = walk(dir, "", 0); err != nil {
		return nil, err
	}
	sort.Slice(scripts, func(i, j int) bool { return scripts[i].Name < scripts[j].Name })
	for _, required := range []string{"S90routerforge", "S91routerforge-admin"} {
		found := false
		for _, s := range scripts {
			found = found || s.Name == required
		}
		if !found {
			record(required, fmt.Errorf("required service script missing or rejected: %s: %w", required, ErrOffline))
		}
	}
	if issueCount != 0 {
		return nil, fmt.Errorf("startup inventory rejected %d item(s), first %d: %w", issueCount, len(issues), errors.Join(issues...))
	}
	return scripts, nil
}

// Keep Entware's lexical start / reverse stop ordering, but run each script
// independently so a later successful script cannot hide an earlier failure.
// Shell fragments (*.sh) are sourced in a dedicated shell like rc.unslung.
// The only executable actions are the fixed native lifecycle commands.
func currentRunService(ctx context.Context, spec currentServiceSpec, action, caller string) (int, string, error) {
	return currentRunServiceAt(ctx, "/opt/etc/init.d", spec, action, caller)
}
func currentRunServiceAt(ctx context.Context, dir string, spec currentServiceSpec, action, caller string) (int, string, error) {
	if action != "start" && action != "stop" && action != "check" {
		return -1, "", ErrOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	path := filepath.Join(dir, spec.Name)
	var cmd *exec.Cmd
	var err error
	if strings.HasSuffix(spec.Name, ".sh") {
		cmd, err = safety.CommandContext(ctx, "/bin/sh", "-c", `script=$1; shift; . "$script"`, "rc.unslung", path, action, caller)
	} else {
		cmd, err = safety.CommandContext(ctx, path, action, caller)
	}
	if err != nil {
		return -1, "", err
	}
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/opt/sbin:/opt/bin:/opt/usr/sbin:/opt/usr/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LD_LIBRARY_PATH=", "ACTION=" + action, "CALLER=" + caller}
	cmd.WaitDelay = 2 * time.Second
	var output currentConfigOutput
	if action == "check" {
		cmd.Stdout = &output
	}
	err = cmd.Run()
	if ctx.Err() != nil {
		return -1, "", ctx.Err()
	}
	if err == nil {
		return 0, output.String(), nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return exit.ExitCode(), output.String(), nil
	}
	return -1, "", err
}

type currentServiceRunner func(context.Context, currentServiceSpec, string, string) (int, string, error)

func currentStartWith(ctx context.Context, scripts []currentServiceSpec, caller string, run currentServiceRunner) (map[string]bool, error) {
	started := map[string]bool{}
	var failures []error
	for _, s := range scripts {
		code, _, err := run(ctx, s, "start", caller)
		if err == nil && s.Standard && !currentServiceRequired(s.Name) && (code == 8 || (code == 7 && caller == "cron")) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return started, err
		}
		if err != nil || code != 0 {
			if err == nil {
				err = fmt.Errorf("exit %d", code)
			}
			failure := fmt.Errorf("service start failed: %s: %w", s.Name, err)
			if currentServiceRequired(s.Name) {
				failures = append(failures, failure)
			}
			started[s.Name] = false
			continue
		}
		started[s.Name] = true
	}
	return started, errors.Join(failures...)
}
func currentStartServices(ctx context.Context, scripts []currentServiceSpec, caller string) (map[string]bool, error) {
	return currentStartWith(ctx, scripts, caller, currentRunService)
}

func currentStopWith(ctx context.Context, scripts []currentServiceSpec, caller string, run currentServiceRunner) error {
	var failures []error
	for i := len(scripts) - 1; i >= 0; i-- {
		s := scripts[i]
		code, _, err := run(ctx, s, "stop", caller)
		// Standard rc.func's check && stop may return 1 for an already
		// stopped service. The independent proc gate is still mandatory.
		if err != nil || (code != 0 && !(s.Standard && code == 1)) {
			if err == nil {
				err = fmt.Errorf("exit %d", code)
			}
			failures = append(failures, fmt.Errorf("service stop failed: %s: %w", s.Name, err))
		}
	}
	return errors.Join(failures...)
}
func currentStopServices(ctx context.Context, scripts []currentServiceSpec, caller string) error {
	return currentStopWith(ctx, scripts, caller, currentRunService)
}

var currentANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func currentNativeCheck(code int, output string) (verified, dead bool) {
	text := currentANSI.ReplaceAllString(output, "")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, " dead.") || line == "dead." {
			dead = true
		}
		if strings.HasSuffix(line, " alive.") || line == "alive." {
			verified = true
		}
	}
	return code == 0 && verified && !dead, dead || code != 0
}

func currentKnownRunning(paths []string) bool {
	var wanted []os.FileInfo
	for _, p := range paths {
		if st, e := os.Stat(p); e == nil {
			wanted = append(wanted, st)
		}
	}
	pids, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, p := range pids {
		st, e := os.Stat(filepath.Join("/proc", p.Name(), "exe"))
		if e != nil {
			continue
		}
		for _, want := range wanted {
			if os.SameFile(st, want) {
				return true
			}
		}
	}
	return false
}

// Third-party scripts without the standard check contract are not rejected
// just because they are unfamiliar. Report their health as unverified, never
// as an all-services PASS. Only the management services gate activation.
func currentServiceHealth(ctx context.Context, scripts []currentServiceSpec, started map[string]bool, caller string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for _, s := range scripts {
		if !currentServiceRequired(s.Name) {
			continue
		}
		if !started[s.Name] {
			return false, fmt.Errorf("required service did not start: %s", s.Name)
		}
		for !currentKnownRunning(currentServiceBinaries[s.Name]) {
			select {
			case <-ctx.Done():
				return false, fmt.Errorf("service health not verified: %s: %w", s.Name, ctx.Err())
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	for {
		if currentHTTPHealth(ctx, "http://127.0.0.1:2233/api/health", "") == nil && currentHTTPHealth(ctx, "http://localhost/v1/health", "/opt/var/run/routerforge-admin.sock") == nil {
			break
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("RouterForge health unavailable: %w", ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	unverified := false
	for _, s := range scripts {
		if currentServiceRequired(s.Name) {
			continue
		}
		running, attempted := started[s.Name]
		if !running {
			unverified = unverified || attempted
			continue
		}
		if ctx.Err() != nil {
			return true, nil
		}
		if paths, known := currentServiceBinaries[s.Name]; known {
			unverified = unverified || !currentKnownRunning(paths)
		} else if s.Standard {
			code, out, err := currentRunService(ctx, s, "check", caller)
			verified, _ := currentNativeCheck(code, out)
			unverified = unverified || err != nil || !verified
		} else {
			unverified = true
		}
	}
	return unverified, nil
}

func currentWaitQuiescent(ctx context.Context, check func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		err := check(ctx)
		if err == nil || !errors.Is(err, errCurrentVolumeInUse) {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

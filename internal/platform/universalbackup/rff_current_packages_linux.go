package universalbackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/apptransaction"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/sys/unix"
)

const currentControlReadyReceipt = "control-packages-ready.json"

type currentInstalledPackage struct{ Version, Arch, Status string }

// OPKG can retain several versions of a package with not-installed status.
// Track every record by its package identity, and separately select the only
// non-historical record. Never let a historical row shadow an installed row.
type currentPackageIdentity struct{ Name, Version, Arch string }
type currentPackageInventory struct {
	records map[currentPackageIdentity]currentInstalledPackage
	active  map[string]currentInstalledPackage
}

func currentOPKGStatus(l currentSwapLayout, root *os.File) (*currentPackageInventory, error) {
	lib, err := currentSwapDir(l, root, "lib", false)
	if err != nil {
		return nil, err
	}
	defer lib.Close()
	db, err := currentSwapDir(l, lib, "opkg", false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	f, err := currentSwapOpen(db, "status", unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := currentSwapStat(f)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0022 != 0 || st.Nlink != 1 {
		return nil, ErrOffline
	}
	data, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if err != nil || len(data) > 16<<20 {
		return nil, ErrLimit
	}
	return currentParseOPKGStatus(data)
}

func currentParseOPKGStatus(data []byte) (*currentPackageInventory, error) {
	result := &currentPackageInventory{
		records: map[currentPackageIdentity]currentInstalledPackage{},
		active:  map[string]currentInstalledPackage{},
	}
	for record, paragraph := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n\n") {
		if strings.TrimSpace(paragraph) == "" {
			continue
		}
		fields := map[string]string{}
		for _, line := range strings.Split(paragraph, "\n") {
			name, value, ok := strings.Cut(line, ": ")
			if !ok {
				continue
			}
			switch name {
			case "Package", "Version", "Architecture", "Status":
				if _, exists := fields[name]; exists {
					return nil, fmt.Errorf("OPKG status record %d duplicate field %s: %w", record+1, name, ErrRestorePlan)
				}
				fields[name] = strings.TrimSpace(value)
			}
		}
		name := fields["Package"]
		if name == "" || fields["Status"] == "" {
			return nil, fmt.Errorf("OPKG status record %d missing Package=%t Status=%t (Package prefix=%t, Status prefix=%t): %w", record+1, name == "", fields["Status"] == "", strings.HasPrefix(paragraph, "Package:") || strings.Contains(paragraph, "\nPackage:"), strings.HasPrefix(paragraph, "Status:") || strings.Contains(paragraph, "\nStatus:"), ErrRestorePlan)
		}
		p := currentInstalledPackage{fields["Version"], fields["Architecture"], fields["Status"]}
		status := strings.Fields(p.Status)
		if p.Version == "" || p.Arch == "" || len(status) != 3 {
			return nil, fmt.Errorf("OPKG status record %d invalid version, architecture or status: %w", record+1, ErrRestorePlan)
		}
		// State flag ordering is a serialization detail; preserve the flags.
		flags := strings.Split(status[1], ",")
		sort.Strings(flags)
		status[1] = strings.Join(flags, ",")
		p.Status = strings.Join(status, " ")
		id := currentPackageIdentity{name, p.Version, p.Arch}
		if _, exists := result.records[id]; exists {
			return nil, fmt.Errorf("OPKG status record %d duplicate package identity: %w", record+1, ErrRestorePlan)
		}
		result.records[id] = p
		if status[2] == "not-installed" {
			continue
		}
		// Treat every other state conservatively, including partially installed
		// packages and residual configuration, not just fully installed rows.
		if _, exists := result.active[name]; exists {
			return nil, fmt.Errorf("OPKG status record %d multiple non-historical package records: %w", record+1, ErrRestorePlan)
		}
		result.active[name] = p
	}
	return result, nil
}

func currentPackageInstalled(p currentInstalledPackage) bool {
	fields := strings.Fields(p.Status)
	return len(fields) == 3 && fields[0] == "install" && fields[2] == "installed"
}

// A status record with an unregistered architecture is silently ignored by
// OPKG on load, then disappears when OPKG serializes its database. Retain all
// archived architecture tokens in the isolated configuration, not just the
// architecture of the two new IPKs. No feeds or archived config are imported.
func currentOfflineOPKGConfig(before *currentPackageInventory, target string) (string, error) {
	if before == nil || target != "aarch64-3.10" {
		return "", ErrRestorePlan
	}
	architectures := map[string]bool{}
	for id := range before.records {
		arch := id.Arch
		// These values are emitted as configuration tokens, never directives.
		// Reject whitespace, quoting, comments and other special characters.
		if len(arch) == 0 || len(arch) > 128 {
			return "", fmt.Errorf("invalid archived OPKG architecture: %w", ErrRestorePlan)
		}
		for i, c := range arch {
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || (i > 0 && (c == '.' || c == '_' || c == '-' || c == '+')) {
				continue
			}
			return "", fmt.Errorf("invalid archived OPKG architecture token: %w", ErrRestorePlan)
		}
		if arch != "all" && arch != target {
			architectures[arch] = true
		}
		if len(architectures) > 128 {
			return "", fmt.Errorf("too many archived OPKG architectures: %w", ErrRestorePlan)
		}
	}
	names := make([]string, 0, len(architectures))
	for arch := range architectures {
		names = append(names, arch)
	}
	sort.Strings(names)
	var config strings.Builder
	config.WriteString("dest root /\narch all 1\n")
	// Keep the verified control-package target preferred. Additional values
	// merely allow the existing records to be loaded; no new IPK from those
	// architectures can be selected from a feed because there are no feeds.
	for _, arch := range names {
		fmt.Fprintf(&config, "arch %s 1\n", arch)
	}
	fmt.Fprintf(&config, "arch %s 10\n", target)
	return config.String(), nil
}

func currentCheckControlVersions(before, after *currentPackageInventory, plan apptransaction.Plan) error {
	if before == nil || after == nil {
		return ErrRestorePlan
	}
	managed := map[string]bool{}
	for _, pkg := range plan.Packages {
		p := after.active[pkg.Name]
		if !currentPackageInstalled(p) || p.Version != pkg.Version || p.Arch != plan.Target {
			return fmt.Errorf("OPKG did not install the verified %s version", pkg.Name)
		}
		managed[pkg.Name] = true
	}
	// Report all independent inventory discrepancies in one bounded,
	// deterministic diagnostic rather than a random first map entry.
	var changes []string
	for id, old := range before.records {
		if managed[id.Name] {
			continue
		}
		got, present := after.records[id]
		if !present {
			changes = append(changes, fmt.Sprintf("removed %q version=%q arch=%q status=%q", id.Name, id.Version, id.Arch, old.Status))
		} else if got != old {
			changes = append(changes, fmt.Sprintf("changed %q version=%q arch=%q status=%q -> %q", id.Name, id.Version, id.Arch, old.Status, got.Status))
		}
	}
	for id, got := range after.records {
		if _, present := before.records[id]; !present && !managed[id.Name] {
			changes = append(changes, fmt.Sprintf("added %q version=%q arch=%q status=%q", id.Name, id.Version, id.Arch, got.Status))
		}
	}
	if len(changes) > 0 {
		sort.Strings(changes)
		count := len(changes)
		if count > 16 {
			changes = changes[:16]
		}
		return fmt.Errorf("OPKG changed other package records (%d): %s", count, strings.Join(changes, "; "))
	}
	return nil
}

func currentStaticExecutable(f *os.File) error {
	st, err := currentSwapStat(f)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0022 != 0 || st.Mode&0100 == 0 || st.Size < 1 || st.Size > 64<<20 {
		return ErrOffline
	}
	bin, err := elf.NewFile(f)
	if err != nil {
		return ErrOffline
	}
	for _, header := range bin.Progs {
		if header.Type == elf.PT_INTERP || header.Type == elf.PT_DYNAMIC {
			return fmt.Errorf("offline OPKG requires a static executable")
		}
	}
	return nil
}

// The Core IPK owns exactly these two zero-length feature/ABI markers.
// They can be replaced by normal OPKG installation; user configuration
// (all other names, content, inode, attributes, and metadata) must not change.
func currentControlMarker(name string) bool {
	return name == "package-management.enabled" || name == "module-abi-v1"
}

func currentSettingsFingerprint(ctx context.Context, l currentSwapLayout) (uint64, string, error) {
	etc, err := currentSwapDir(l, l.stage, "etc", false)
	if err != nil {
		return 0, "", err
	}
	defer etc.Close()
	settings, err := currentSwapDir(l, etc, "routerforge", false)
	if err != nil {
		return 0, "", err
	}
	defer settings.Close()
	st, err := currentSwapStat(settings)
	if err != nil {
		return 0, "", err
	}
	attrs, err := workerReadAttrs(fdPath(settings), false)
	if err != nil {
		return 0, "", err
	}
	// Directory mtime can change when package-owned marker entries change.
	// The inode, owner, mode and xattrs of the settings directory still match.
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err = enc.Encode(struct {
		UID, GID, Mode uint32
		Attrs          map[string][]byte
	}{st.Uid, st.Gid, st.Mode, attrs}); err != nil {
		return 0, "", err
	}
	names, err := currentSwapNames(settings)
	if err != nil {
		return 0, "", err
	}
	sort.Strings(names)
	budget, err := fullBudget()
	if err != nil {
		return 0, "", err
	}
	for _, name := range names {
		if currentControlMarker(name) {
			continue
		}
		ino, digest, err := workerFingerprint(ctx, settings, name, l.mount, budget)
		if err != nil {
			return 0, "", err
		}
		if err = enc.Encode(struct {
			Name  string
			Inode uint64
			Hash  string
		}{name, ino, digest}); err != nil {
			return 0, "", err
		}
	}
	return st.Ino, hex.EncodeToString(hash.Sum(nil)), nil
}

func currentCheckControlMarkers(l currentSwapLayout, required bool) error {
	etc, err := currentSwapDir(l, l.stage, "etc", false)
	if err != nil {
		return err
	}
	defer etc.Close()
	settings, err := currentSwapDir(l, etc, "routerforge", false)
	if err != nil {
		return err
	}
	defer settings.Close()
	for _, name := range []string{"package-management.enabled", "module-abi-v1"} {
		f, err := currentSwapOpen(settings, name, unix.O_PATH)
		if errors.Is(err, unix.ENOENT) && !required {
			continue
		}
		if err != nil {
			return err
		}
		st, err := currentSwapStat(f)
		mount, me := currentSwapMount(f)
		f.Close()
		if err != nil || me != nil || mount != l.mount || uint64(st.Dev) != l.dev || st.Uid != 0 || st.Mode != unix.S_IFREG|0644 || st.Size != 0 || st.Nlink != 1 {
			return fmt.Errorf("invalid control package marker: %s", name)
		}
	}
	return nil
}

// The chroot contains the staged tree, a verified package pair and two
// trusted static executables. It contains neither the live tree nor the
// rollback journal. No feed, shell, or executable from the archive is
// used by the package command.
func currentRunOfflineOPKG(ctx context.Context, root *os.File, targets []string, arch string) error {
	if len(targets) != 2 {
		return ErrOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	args := []string{"--offline-root", "/", "-f", "/opkg.conf", "--force-reinstall", "--force-downgrade", "install"}
	args = append(args, targets...)
	cmd, err := safety.CommandContext(ctx, "/opkg", args...)
	if err != nil {
		return fmt.Errorf("offline OPKG command: %w", err)
	}
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: fdPath(root)}
	cmd.Env = []string{"PATH=/bin", "TMPDIR=/tmp", "LC_ALL=C"}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("offline OPKG installation failed: %w", err)
	}
	return nil
}

func currentPrepareControlPackages(ctx context.Context, l currentSwapLayout, key []byte, archiveDigest, version string, worker *os.File) error {
	if runtime.GOARCH != "arm64" {
		return fmt.Errorf("official Dev recovery packages require aarch64-3.10")
	}
	live, err := currentOPKGStatus(l, l.live)
	if err != nil {
		return err
	}
	for _, name := range []string{"routerforge-core", "routerforge-admin"} {
		p := live.active[name]
		if !currentPackageInstalled(p) || p.Arch != "aarch64-3.10" || p.Version != version {
			return fmt.Errorf("running and installed Core/Admin versions must match")
		}
	}
	plan, err := apptransaction.FetchInstalledDevControlPlan(ctx, "recovery-control", version)
	if err != nil {
		return err
	}
	assetDir := fdPath(l.work) + "/control-ipks"
	if err = os.Mkdir(assetDir, 0700); err != nil {
		return err
	}
	// The existing staging adapter validates pathname and directory ownership.
	// Use a real path and check that it names the mounted workspace.
	root, err := os.Readlink(fdPath(l.work))
	if err != nil {
		return err
	}
	assets, err := apptransaction.NewStaging(root+"/control-ipks", plan)
	if err != nil {
		return err
	}
	for _, pkg := range plan.Packages {
		if err = assets.Prepare(ctx, pkg); err != nil {
			return err
		}
	}
	opkg, err := os.OpenFile("/opt/bin/opkg", os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer opkg.Close()
	if err = currentInstallControlPackages(ctx, l, key, archiveDigest, plan, worker, opkg, assets.OpenVerified, func() error { return currentNativeVolume(l.live) }); err != nil {
		return err
	}
	// The current Admin IPK must actually contain the independent worker.
	bin, err := currentSwapDir(l, l.stage, "bin", false)
	if err != nil {
		return err
	}
	defer bin.Close()
	installed, err := currentSwapOpen(bin, "routerforge-current-restore-worker", unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer installed.Close()
	if _, err = worker.Seek(0, io.SeekStart); err != nil {
		return err
	}
	expected, err := currentWorkerDigest(worker, 0755)
	if err != nil {
		return err
	}
	got, err := currentWorkerDigest(installed, 0755)
	if err != nil || got != expected {
		return fmt.Errorf("installed Admin worker differs from the running version")
	}
	return nil
}

// The actual package application is shared by the device and the private
// acceptance test. Only production callers may select the official release
// and access the live OPKG; tests supply verified package descriptors and a
// trusted native OPKG in a disposable chroot.
func currentInstallControlPackages(ctx context.Context, l currentSwapLayout, key []byte, archiveDigest string, plan apptransaction.Plan, worker, opkg *os.File, openVerified func(apptransaction.Package) (*os.File, error), stable func() error) (retErr error) {
	phase := "validate-plan-input"
	defer func() {
		if retErr != nil {
			retErr = fmt.Errorf("control package preparation [%s]: %w", phase, retErr)
		}
	}()
	if openVerified == nil || stable == nil || len(plan.Packages) != 2 || plan.Target != "aarch64-3.10" {
		return ErrRestorePlan
	}
	phase = "validate-plan-hash"
	if _, err := plan.Hash(); err != nil {
		return err
	}
	phase = "validate-package-pair"
	if !((plan.Packages[0].Name == "routerforge-core" && plan.Packages[1].Name == "routerforge-admin") || (plan.Packages[0].Name == "routerforge-admin" && plan.Packages[1].Name == "routerforge-core")) {
		return ErrRestorePlan
	}
	phase = "check-live-before-prepare"
	if err := stable(); err != nil {
		return err
	}
	phase = "load-stage-receipt"
	var ready currentStagePlan
	if err := currentSwapLoad(l.work, currentStageReceipt, key, &ready); err != nil {
		return err
	}
	phase = "check-stage-digest"
	if ready.ArchiveDigest != archiveDigest {
		return ErrRestorePlan
	}
	phase = "check-stage-identity-before-prepare"
	if err := currentSwapPinned(l, ready.Layout); err != nil {
		return err
	}
	phase = "read-archived-opkg-status"
	before, err := currentOPKGStatus(l, l.stage)
	if err != nil {
		return err
	}
	phase = "derive-offline-opkg-architectures"
	config, err := currentOfflineOPKGConfig(before, plan.Target)
	if err != nil {
		return err
	}
	phase = "check-archived-control-markers"
	if err = currentCheckControlMarkers(l, false); err != nil {
		return err
	}
	phase = "fingerprint-archived-settings"
	configInode, configHash, err := currentSettingsFingerprint(ctx, l)
	if err != nil {
		return err
	}
	phase = "validate-static-opkg"
	if err = currentStaticExecutable(opkg); err != nil {
		return err
	}
	phase = "create-package-sandbox"
	if err = unix.Mkdirat(int(l.work.Fd()), "pkg-root", 0700); err != nil {
		return err
	}
	sandbox, err := currentSwapDir(l, l.work, "pkg-root", true)
	if err != nil {
		return err
	}
	defer sandbox.Close()
	for _, name := range []string{"bin", "tmp"} {
		if err = unix.Mkdirat(int(sandbox.Fd()), name, 0700); err != nil {
			return err
		}
	}
	bin, err := currentSwapDir(l, sandbox, "bin", true)
	if err != nil {
		return err
	}
	defer bin.Close()
	phase = "copy-trusted-gzip-worker"
	if _, err = worker.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err = currentPublishWorkerFile(bin, "gzip", 0700, worker); err != nil {
		return err
	}
	if err = unix.Linkat(int(bin.Fd()), "gzip", int(bin.Fd()), "gunzip", 0); err != nil {
		return err
	}
	phase = "copy-trusted-opkg"
	if err = currentPublishWorkerFile(sandbox, "opkg", 0700, opkg); err != nil {
		return err
	}
	phase = "write-opkg-config"
	if err = currentPublishWorkerFile(sandbox, "opkg.conf", 0600, strings.NewReader(config)); err != nil {
		return err
	}
	phase = "copy-verified-ipks"
	var names []string
	for _, pkg := range plan.Packages {
		f, err := openVerified(pkg)
		if err != nil {
			return err
		}
		err = currentPublishWorkerFile(sandbox, pkg.Asset, 0600, f)
		f.Close()
		if err != nil {
			return err
		}
		names = append(names, "/"+pkg.Asset)
	}
	phase = "check-live-before-sandbox-move"
	if err = stable(); err != nil {
		return err
	}
	phase = "check-stage-identity-before-sandbox-move"
	if err = currentSwapPinned(l, ready.Layout); err != nil {
		return err
	}
	phase = "move-stage-into-sandbox"
	links, err := currentLinkManifest(l.work, l.mount)
	if err != nil {
		return err
	}
	if err = unix.Renameat2(int(l.work.Fd()), "opt", int(sandbox.Fd()), "opt", unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	// OPKG receives Core before Admin (whose dependency is Core).
	if plan.Packages[0].Name == "routerforge-admin" {
		names[0], names[1] = names[1], names[0]
	}
	phase = "run-offline-opkg-and-return-stage"
	installErr := currentRunOfflineOPKG(ctx, sandbox, names, plan.Target)
	moveErr := unix.Renameat2(int(sandbox.Fd()), "opt", int(l.work.Fd()), "opt", unix.RENAME_NOREPLACE)
	if err = errors.Join(installErr, moveErr, sandbox.Sync(), l.work.Sync()); err != nil {
		return err
	}
	phase = "restore-entware-links"
	if err = currentRestoreLinkManifest(l.work, l.mount, links); err != nil {
		return fmt.Errorf("restore Entware link topology: %w", err)
	}
	phase = "validate-entware-base"
	if err = currentValidateEntwareBase(l, l.work); err != nil {
		return err
	}
	phase = "check-stage-identity-after-opkg"
	if err = currentSwapPinned(l, ready.Layout); err != nil {
		return err
	}
	phase = "read-prepared-opkg-status"
	after, err := currentOPKGStatus(l, l.stage)
	if err != nil {
		return err
	}
	phase = "verify-installed-versions"
	if err = currentCheckControlVersions(before, after, plan); err != nil {
		return err
	}
	phase = "verify-installed-control-markers"
	if err = currentCheckControlMarkers(l, true); err != nil {
		return err
	}
	phase = "verify-archived-settings"
	i, hash, err := currentSettingsFingerprint(ctx, l)
	if err != nil {
		return fmt.Errorf("offline OPKG modified archived RouterForge settings (fingerprint failed: %v)", err)
	}
	if i != configInode || !bytes.Equal([]byte(hash), []byte(configHash)) {
		return fmt.Errorf("offline OPKG modified archived RouterForge settings (inode mismatch=%t, fingerprint mismatch=%t)", i != configInode, hash != configHash)
	}
	phase = "normalize-private-staged-startup-owners"
	if err = currentNormalizeStagedStartup(l, key); err != nil {
		return err
	}
	phase = "read-fingerprint-budget"
	budget, err := fullBudget()
	if err != nil {
		return err
	}
	phase = "fingerprint-prepared-tree"
	i, hash, err = workerFingerprint(ctx, l.work, "opt", l.mount, budget)
	if err != nil {
		return fmt.Errorf("prepared tree fingerprint failed (%v): %w", err, ErrRestorePlan)
	}
	if i != ready.Tree {
		return fmt.Errorf("prepared tree inode mismatch: %w", ErrRestorePlan)
	}
	phase = "save-control-ready-receipt"
	ready.Fingerprint = hash
	return currentSwapSave(l.work, currentControlReadyReceipt, key, ready)
}

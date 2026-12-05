package apptransaction

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var versionedRelease = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:~beta\.([1-9][0-9]*))?$`)

type releaseVersionOrder struct {
	base   [3]uint64
	beta   uint64
	stable bool
}

func parseVersionedRelease(v string) (releaseVersionOrder, error) {
	var out releaseVersionOrder
	m := versionedRelease.FindStringSubmatch(v)
	if len(v) > 128 || m == nil {
		return out, errors.New("invalid versioned release package")
	}
	for i := range out.base {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return out, err
		}
		out.base[i] = n
	}
	out.stable = m[4] == ""
	if !out.stable {
		n, err := strconv.ParseUint(m[4], 10, 64)
		if err != nil {
			return out, err
		}
		out.beta = n
	}
	return out, nil
}

func releaseVersionLess(a, b releaseVersionOrder) bool {
	for i := range a.base {
		if a.base[i] != b.base[i] {
			return a.base[i] < b.base[i]
		}
	}
	if a.stable != b.stable {
		return !a.stable
	}
	return a.beta < b.beta
}

func betaPackageVersion(v string) bool {
	p, e := parseVersionedRelease(v)
	return e == nil && p.base[0] >= 1
}

func devRevision(v string) (uint64, error) {
	s, ok := strings.CutPrefix(v, "1~dev.r")
	if !ok {
		return 0, errors.New("not a dev version")
	}
	n, sha, ok := strings.Cut(s, ".")
	if !ok || len(sha) != 12 {
		return 0, errors.New("invalid dev version")
	}
	for _, c := range sha {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return 0, errors.New("invalid dev version")
		}
	}
	for _, c := range n {
		if c < '0' || c > '9' {
			return 0, errors.New("invalid revision")
		}
	}
	return strconv.ParseUint(n, 10, 64)
}

func allowUpgrade(current, target string) error {
	old, err := devRevision(current)
	if err != nil {
		return err
	}
	next, err := devRevision(target)
	if err != nil {
		return err
	}
	if current != target && next <= old {
		return errors.New("downgrade or same-revision replacement rejected")
	}
	return nil
}

// ValidateReleaseUpgrade retains the strict forward-only API used by existing
// lifecycle acceptance. Channel switching is a separate, explicit decision.
func ValidateReleaseUpgrade(channel, current, target string) error {
	if channel == "dev" {
		return allowUpgrade(current, target)
	}
	if channel != "beta" || !betaPackageVersion(target) {
		return errors.New("unsupported release upgrade")
	}
	next, _ := parseVersionedRelease(target)
	if _, err := devRevision(current); err == nil {
		return nil
	}
	old, err := parseVersionedRelease(current)
	if err != nil {
		return err
	}
	if current == target || releaseVersionLess(old, next) {
		return nil
	}
	return errors.New("downgrade or same-version replacement rejected")
}

// ReleaseUpgradeDecision is used only for official, user-selected release
// channels. A numerical downgrade is permitted between different version
// families, not as a rollback within the selected release family.
// A stable version carried unchanged in a Beta index remains a stable version.
func ReleaseUpgradeDecision(channel, current, target string) (forceDowngrade bool, err error) {
	_, oldDev := devRevision(current)
	if channel == "dev" {
		if _, e := devRevision(target); e != nil {
			return false, e
		}
		if oldDev == nil {
			return false, allowUpgrade(current, target)
		}
		old, e := parseVersionedRelease(current)
		if e != nil {
			return false, e
		}
		// The rolling train is 1~dev; all 1.x.y and later sort above it.
		return old.base[0] >= 1, nil
	}
	if channel != "beta" && channel != "stable" {
		return false, errors.New("unsupported release channel")
	}
	next, e := parseVersionedRelease(target)
	if e != nil || (channel == "stable" && !next.stable) {
		return false, errors.New("invalid channel release version")
	}
	if channel == "beta" && next.base[0] < 1 {
		return false, errors.New("unsupported legacy Beta target")
	}
	if oldDev == nil {
		// Stable 0.x would be numerically below 1~dev; it is not our current
		// stable release, but still an explicit switch of version family.
		return next.base[0] == 0, nil
	}
	old, e := parseVersionedRelease(current)
	if e != nil {
		return false, e
	}
	if current == target || releaseVersionLess(old, next) {
		return false, nil
	}
	if (channel == "beta" && old.stable && !next.stable) || (channel == "stable" && !old.stable && next.stable) {
		return true, nil
	}
	return false, errors.New("downgrade within selected release family rejected")
}

// The worker must not introduce a force flag on its own. The installed source
// of every numerical downgrade was frozen by Core into the confirmed plan.
func admittedReleaseUpgrade(channel, current, target, downgradeFrom string) (bool, error) {
	force, err := ReleaseUpgradeDecision(channel, current, target)
	if err != nil {
		return false, err
	}
	if current == target {
		return false, nil
	}
	if force {
		if downgradeFrom == "" || current != downgradeFrom {
			return false, errors.New("channel transition source version changed")
		}
	} else if downgradeFrom != "" {
		return false, errors.New("channel transition source version changed")
	}
	return force, nil
}

// No force-reinstall, force-depends, force-removal or config overwrite flags.
func ReleaseInstallArgs(forceDowngrade bool, path string) []string {
	if forceDowngrade {
		return []string{"--force-downgrade", "install", path}
	}
	return []string{"install", path}
}

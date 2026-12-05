//go:build linux

package apptransaction

import (
	"errors"
	"os"
	"regexp"
	"runtime"
	"strconv"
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

// ValidateReleaseUpgrade is the common planner/OPKG admission. Dev keeps its
// exact SHA/revision contract. Beta admits strictly forward semantic versions
// and the explicit migration from the old rolling Dev version scheme. Stable
// release execution is intentionally not enabled here.
func ValidateReleaseUpgrade(channel, current, target string) error {
	if channel == "dev" {
		return allowUpgrade(current, target)
	}
	if channel != "beta" || !betaPackageVersion(target) {
		return errors.New("unsupported release upgrade")
	}
	next, _ := parseVersionedRelease(target)
	if _, err := devRevision(current); err == nil {
		// 1~dev.rN.sha sorts below every 1.x.y or later OPKG version.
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

func ReleasePlanTargetSupported(channel, target string) bool {
	if channel == "dev" {
		return target == "aarch64-3.10"
	}
	return channel == "beta" && (target == "aarch64-3.10" || target == "mips-3.4" || target == "mipsel-3.4")
}

func workerBuildChannelTarget(version, arch string) (channel, target string) {
	if _, err := devRevision(version); err == nil && arch == "arm64" {
		return "dev", "aarch64-3.10"
	}
	v, err := parseVersionedRelease(version)
	if err != nil || v.base[0] < 1 || v.stable {
		return "", ""
	}
	switch arch {
	case "arm64":
		return "beta", "aarch64-3.10"
	case "mips":
		return "beta", "mips-3.4"
	case "mipsle":
		return "beta", "mipsel-3.4"
	default:
		return "", ""
	}
}

func WorkerBuildSupported(version, arch string) bool {
	ch, _ := workerBuildChannelTarget(version, arch)
	return ch != ""
}

func WorkerBuildMatches(version, arch, channel, target string) bool {
	ch, tr := workerBuildChannelTarget(version, arch)
	return ch != "" && ch == channel && tr == target
}

func simpleDeviceScope(version string) bool {
	return runtime.GOOS == "linux" && os.Geteuid() == 0 && WorkerBuildSupported(version, runtime.GOARCH)
}

func simplePlanScope(version string, p Plan) bool {
	return simpleDeviceScope(version) && WorkerBuildMatches(version, runtime.GOARCH, p.Channel, p.Target)
}

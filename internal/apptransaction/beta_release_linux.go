//go:build linux

package apptransaction

import (
	"os"
	"runtime"
)

func ReleasePlanTargetSupported(channel, target string) bool {
	if channel == "dev" {
		return target == "aarch64-3.10"
	}
	return (channel == "beta" || channel == "stable") && (target == "aarch64-3.10" || target == "mips-3.4" || target == "mipsel-3.4")
}

func workerBuildChannelTarget(version, arch string) (channel, target string) {
	if _, err := devRevision(version); err == nil && arch == "arm64" {
		return "dev", "aarch64-3.10"
	}
	v, err := parseVersionedRelease(version)
	if err != nil || v.base[0] < 1 {
		return "", ""
	}
	switch arch {
	case "arm64":
		if v.stable {
			return "stable", "aarch64-3.10"
		}
		return "beta", "aarch64-3.10"
	case "mips":
		if v.stable {
			return "stable", "mips-3.4"
		}
		return "beta", "mips-3.4"
	case "mipsle":
		if v.stable {
			return "stable", "mipsel-3.4"
		}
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

// A packaged worker can execute either supported official rolling/versioned
// channel for its own architecture, even during a channel transition.
func WorkerCanTarget(version, arch, channel, target string) bool {
	_, installedTarget := workerBuildChannelTarget(version, arch)
	return installedTarget != "" && installedTarget == target && ReleasePlanTargetSupported(channel, target)
}

func simpleDeviceScope(version string) bool {
	return runtime.GOOS == "linux" && os.Geteuid() == 0 && WorkerBuildSupported(version, runtime.GOARCH)
}

func simplePlanScope(version string, p Plan) bool {
	return simpleDeviceScope(version) && WorkerCanTarget(version, runtime.GOARCH, p.Channel, p.Target)
}

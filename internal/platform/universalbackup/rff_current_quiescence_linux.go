//go:build linux

package universalbackup

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const currentProcLimit = 8 << 20

var errCurrentVolumeInUse = errors.New("Entware volume in use")

type currentMountRow struct{ id, device, root, point, fs string }

func currentMountUnescape(s string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out.WriteByte(s[i])
			continue
		}
		if i+3 >= len(s) {
			return "", fmt.Errorf("invalid mountinfo escape")
		}
		switch s[i+1 : i+4] {
		case "040":
			out.WriteByte(' ')
		case "011":
			out.WriteByte('\t')
		case "012":
			out.WriteByte('\n')
		case "134":
			out.WriteByte('\\')
		default:
			return "", fmt.Errorf("invalid mountinfo escape")
		}
		i += 3
	}
	return out.String(), nil
}
func currentPathWithin(parent, child string) bool {
	return parent == child || strings.HasPrefix(child, strings.TrimSuffix(parent, "/")+"/")
}

// Validate the real filesystem root, not merely a path under /opt. Multiple
// full-root aliases (e.g. /tmp/mnt/UUID and /opt) are permitted. Submounts and
// alternate roots of the same block device are not safe to exchange.
func currentRestoreMountAliases(r io.Reader, mount, device string) ([]string, error) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), 256<<10)
	var rows []currentMountRow
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) < 10 {
			return nil, fmt.Errorf("invalid mountinfo")
		}
		sep := -1
		for i := 6; i < len(f); i++ {
			if f[i] == "-" {
				sep = i
				break
			}
		}
		if sep < 6 || sep+3 >= len(f) {
			return nil, fmt.Errorf("invalid mountinfo separator")
		}
		root, e := currentMountUnescape(f[3])
		if e != nil {
			return nil, e
		}
		point, e := currentMountUnescape(f[4])
		if e != nil {
			return nil, e
		}
		if !filepath.IsAbs(root) || !filepath.IsAbs(point) || filepath.Clean(root) != root || filepath.Clean(point) != point {
			return nil, fmt.Errorf("invalid mount path")
		}
		rows = append(rows, currentMountRow{f[0], f[2], root, point, f[sep+1]})
		if len(rows) > 16384 {
			return nil, fmt.Errorf("mount limit")
		}
	}
	if e := s.Err(); e != nil {
		return nil, e
	}
	found := false
	var aliases []string
	for _, m := range rows {
		if m.id == mount {
			if m.device != device || m.root != "/" || m.fs != "ext4" || m.point == "/" {
				return nil, fmt.Errorf("not an independent ext4 filesystem root")
			}
			found = true
		}
		if m.device == device {
			if m.root != "/" || m.fs != "ext4" || m.point == "/" {
				return nil, fmt.Errorf("foreign or partial volume mount")
			}
			aliases = append(aliases, m.point)
		}
	}
	if !found || len(aliases) == 0 {
		return nil, fmt.Errorf("target mount not found")
	}
	for _, a := range aliases {
		count := 0
		for _, m := range rows {
			if m.point == a {
				count++
				if m.device != device {
					return nil, fmt.Errorf("overmounted target")
				}
			} else if currentPathWithin(a, m.point) {
				return nil, fmt.Errorf("nested mount on target")
			}
		}
		if count != 1 {
			return nil, fmt.Errorf("ambiguous mount alias")
		}
	}
	return aliases, nil
}

func currentDeviceString(dev uint64) string {
	return fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev))
}

// /proc maps uses hexadecimal major:minor, unlike mountinfo. Inspect only
// device identity; never return memory mappings, command lines or secrets.
func currentMapsUsesDevice(r io.Reader, dev uint64) (bool, error) {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), 256<<10)
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) < 5 {
			return false, fmt.Errorf("invalid proc maps")
		}
		a, b, ok := strings.Cut(f[3], ":")
		if !ok {
			return false, fmt.Errorf("invalid mapped device")
		}
		major, e := strconv.ParseUint(a, 16, 32)
		if e != nil {
			return false, e
		}
		minor, e := strconv.ParseUint(b, 16, 32)
		if e != nil {
			return false, e
		}
		if uint32(major) == unix.Major(dev) && uint32(minor) == unix.Minor(dev) {
			return true, nil
		}
	}
	return false, s.Err()
}

func currentReferenceUsesDevice(path string, dev uint64) (bool, error) {
	var st syscall.Stat_t
	if e := syscall.Stat(path, &st); e != nil {
		if errors.Is(e, os.ErrNotExist) || errors.Is(e, syscall.ESRCH) {
			return false, nil
		}
		return false, e
	}
	return uint64(st.Dev) == dev || (st.Mode&syscall.S_IFMT == syscall.S_IFBLK && uint64(st.Rdev) == dev), nil
}

func currentProcOne(path string, dev uint64) (bool, error) {
	for _, n := range []string{"cwd", "root", "exe"} {
		used, e := currentReferenceUsesDevice(filepath.Join(path, n), dev)
		if used || e != nil {
			return used, e
		}
	}
	fdDir := filepath.Join(path, "fd")
	f, e := os.Open(fdDir)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	if e == nil {
		defer f.Close()
		total := 0
		for {
			names, e := f.Readdirnames(128)
			for _, n := range names {
				total++
				if total > 65536 {
					return false, fmt.Errorf("process descriptor limit")
				}
				used, er := currentReferenceUsesDevice(filepath.Join(fdDir, n), dev)
				if used || er != nil {
					return used, er
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				return false, e
			}
		}
	}
	maps, e := os.Open(filepath.Join(path, "maps"))
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	defer maps.Close()
	lr := &io.LimitedReader{R: maps, N: currentProcLimit + 1}
	used, e := currentMapsUsesDevice(lr, dev)
	if e == nil && !used && lr.N == 0 {
		return false, fmt.Errorf("process map limit")
	}
	return used, e
}

// A conservative observation gate; it cannot freeze arbitrary native
// processes. The independent worker must run before Entware services start
// and repeat the check before each forward/rollback namespace operation.
func currentProcQuiescent(proc string, self int, dev uint64) error {
	f, e := os.Open(proc)
	if e != nil {
		return e
	}
	defer f.Close()
	count := 0
	for {
		names, er := f.Readdirnames(128)
		for _, n := range names {
			pid, e := strconv.Atoi(n)
			if e != nil || pid <= 0 || pid == self {
				continue
			}
			count++
			if count > 65536 {
				return fmt.Errorf("process limit")
			}
			p := filepath.Join(proc, n)
			used, e := currentProcOne(p, dev)
			if e != nil {
				if _, se := os.Stat(p); errors.Is(se, os.ErrNotExist) {
					continue
				}
				return fmt.Errorf("cannot verify process %d: %w", pid, e)
			}
			if used {
				return fmt.Errorf("%w by process %d", errCurrentVolumeInUse, pid)
			}
		}
		if er == io.EOF {
			return nil
		}
		if er != nil {
			return er
		}
	}
}

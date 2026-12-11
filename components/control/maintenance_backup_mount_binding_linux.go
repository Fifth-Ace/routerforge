//go:build linux

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

const backupMountMarker = ".routerforge-backup-volume-v1"

func openMountedBackupDir(id string, create bool) (*os.File, recoveryMount, error) {
	mounts, err := recoveryReadMounts()
	if err != nil {
		return nil, recoveryMount{}, err
	}
	for _, m := range mounts {
		if m.ID != id {
			continue
		}
		root, err := recoveryOpenDir(m.Point, m)
		if err != nil {
			return nil, m, err
		}
		defer root.Close()
		st, err := root.Stat()
		if err != nil {
			return nil, m, err
		}
		opt, err := os.Stat("/opt")
		if err != nil || st.Sys().(*syscall.Stat_t).Dev == opt.Sys().(*syscall.Stat_t).Dev {
			return nil, m, errUniversalExport
		}
		path := filepath.Join(recoveryFDPath(root), "routerforge-universal-backup")
		if create {
			if err = os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, m, err
			}
		}
		dir, err := recoveryOpenDir(path, m)
		return dir, m, err
	}
	return nil, recoveryMount{}, errUniversalExport
}

var mountBlockDeviceRE = regexp.MustCompile(`^[0-9]+:[0-9]+$`)

func mountedBackupDeviceAnchor(m recoveryMount) (string, error) {
	if m.Kind == "smb" {
		return m.anchor, nil
	}
	if !mountBlockDeviceRE.MatchString(m.device) {
		return "", errUniversalExport
	}
	device, err := filepath.EvalSymlinks(filepath.Join("/sys/dev/block", m.device))
	if err != nil || !strings.HasPrefix(device, "/sys/devices/") {
		return "", errUniversalExport
	}
	for path := device; strings.HasPrefix(path, "/sys/devices/"); path = filepath.Dir(path) {
		serial, err := os.ReadFile(filepath.Join(path, "serial"))
		value := strings.TrimSpace(string(serial))
		if err == nil && value != "" && len(value) <= 256 && !strings.ContainsAny(value, "\x00\r\n") {
			return recoveryHash([]byte(m.anchor + ":" + value)), nil
		}
	}
	return "", errUniversalExport
}

func readMountedBackupBinding(dir *os.File, m recoveryMount) (string, error) {
	path := filepath.Join(recoveryFDPath(dir), backupMountMarker)
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	file := os.NewFile(uintptr(fd), backupMountMarker)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 64 || !recoveryFDOnMount(file, m) {
		return "", errUniversalExport
	}
	b, err := io.ReadAll(io.LimitReader(file, 65))
	if err != nil || !recoveryMountRE.Match(b) {
		return "", errUniversalExport
	}
	anchor, err := mountedBackupDeviceAnchor(m)
	if err != nil {
		return "", err
	}
	return recoveryHash([]byte(anchor + ":" + string(b))), nil
}

func checkMountedBackupBinding(dir *os.File, m recoveryMount, expected string) error {
	found, err := readMountedBackupBinding(dir, m)
	if err != nil || found != expected {
		return errUniversalExport
	}
	return nil
}

func createMountedBackupBinding(dir *os.File, m recoveryMount) (string, error) {
	if _, err := mountedBackupDeviceAnchor(m); err != nil {
		return "", err
	}
	existing, err := readMountedBackupBinding(dir, m)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return existing, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	path := filepath.Join(recoveryFDPath(dir), backupMountMarker)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if !recoveryFDOnMount(file, m) {
		return "", errUniversalExport
	}
	if _, err := io.WriteString(file, hex.EncodeToString(raw[:])); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := dir.Sync(); err != nil {
		return "", err
	}
	return readMountedBackupBinding(dir, m)
}

func mountedBackupBindingWorker(args []string, out io.Writer) error {
	if len(args) != 3 || !recoveryMountRE.MatchString(args[1]) || args[2] != "" {
		return errUniversalExport
	}
	if args[0] == "bind-ubr" {
		dir, m, err := openMountedBackupDir(args[1], true)
		if err != nil {
			return err
		}
		defer dir.Close()
		binding, err := createMountedBackupBinding(dir, m)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, binding)
		return err
	}
	if args[0] != "resolve-ubr" {
		return errUniversalExport
	}
	mounts, err := recoveryReadMounts()
	if err != nil {
		return err
	}
	var resolved string
	for _, m := range mounts {
		dir, current, err := openMountedBackupDir(m.ID, false)
		if err != nil {
			continue
		}
		match := checkMountedBackupBinding(dir, current, args[1]) == nil
		dir.Close()
		if match {
			if resolved != "" {
				return errUniversalExport
			}
			resolved = m.ID
		}
	}
	if resolved == "" {
		return errUniversalExport
	}
	_, err = fmt.Fprintln(out, resolved)
	return err
}

func mountedBackupRetireWorker(args []string, out io.Writer) error {
	if len(args) != 5 || args[0] != "retire-ubr" || !recoveryMountRE.MatchString(args[1]) ||
		!externalExportName(args[2]) || !recoveryMountRE.MatchString(args[3]) || !recoveryMountRE.MatchString(args[4]) {
		return errUniversalExport
	}
	dir, m, err := openMountedBackupDir(args[1], false)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := retireMountedBackup(dir, m, args[2], args[3], args[4]); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, args[3])
	return err
}

func retireMountedBackup(dir *os.File, m recoveryMount, name, digest, binding string) error {
	if !externalExportName(name) || checkMountedBackupBinding(dir, m, binding) != nil {
		return errUniversalExport
	}
	path := filepath.Join(recoveryFDPath(dir), name)
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return dir.Sync()
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || !recoveryFDOnMount(f, m) || before.Size() <= 0 ||
		before.Size() > ub.MaxArchiveBytes {
		return errUniversalExport
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(hash, io.LimitReader(f, ub.MaxArchiveBytes+1), make([]byte, 64<<10))
	if err != nil || n != before.Size() || hex.EncodeToString(hash.Sum(nil)) != digest {
		return errUniversalExport
	}
	if err := checkMountedBackupBinding(dir, m, binding); err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(before, current) ||
		current.Size() != before.Size() || !current.ModTime().Equal(before.ModTime()) {
		return errUniversalExport
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return dir.Sync()
}

type mountedBackupProbe struct {
	ArchiveCount int     `json:"archive_count"`
	FreeBytes    *uint64 `json:"free_bytes,omitempty"`
}

func mountedBackupProbeWorker(args []string, out io.Writer) error {
	if len(args) != 3 || !recoveryMountRE.MatchString(args[1]) || !recoveryMountRE.MatchString(args[2]) {
		return errUniversalExport
	}
	dir, m, err := openMountedBackupDir(args[1], false)
	if err != nil {
		return err
	}
	defer dir.Close()
	check := func() error { return checkMountedBackupBinding(dir, m, args[2]) }
	if err := check(); err != nil {
		return err
	}
	files, err := dir.ReadDir(1025)
	if err != nil && err != io.EOF {
		return err
	}
	if len(files) > 1024 {
		return ub.ErrLimit
	}
	var probe mountedBackupProbe
	for _, file := range files {
		if !externalExportName(file.Name()) || !file.Type().IsRegular() {
			continue
		}
		info, err := file.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= ub.MaxArchiveBytes {
			probe.ArchiveCount++
		}
	}
	var fs syscall.Statfs_t
	if err := syscall.Fstatfs(int(dir.Fd()), &fs); err == nil && fs.Bsize > 0 && uint64(fs.Bavail) <= ^uint64(0)/uint64(fs.Bsize) {
		free := uint64(fs.Bavail) * uint64(fs.Bsize)
		probe.FreeBytes = &free
	}
	if err := check(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(probe)
}

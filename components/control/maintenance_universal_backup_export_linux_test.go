//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func TestUniversalExternalCopy(t *testing.T) {
	root := t.TempDir()
	dir, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer dir.Close()
	raw, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", dir.Fd()))
	if e != nil {
		t.Fatal(e)
	}
	var m recoveryMount
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, "mnt_id:") {
			m.mountID = strings.TrimSpace(strings.TrimPrefix(l, "mnt_id:"))
		}
	}
	if m.mountID == "" {
		t.Fatal("mount ID required")
	}
	m.Kind, m.anchor = "smb", "test-share"
	binding, err := createMountedBackupBinding(dir, m)
	if err != nil || !recoveryMountRE.MatchString(binding) {
		t.Fatalf("create binding: %v", err)
	}
	remounted := m
	remounted.ID = strings.Repeat("c", 64)
	if err := checkMountedBackupBinding(dir, remounted, binding); err != nil {
		t.Fatalf("ephemeral ID changed a persistent binding: %v", err)
	}
	wrongShare := remounted
	wrongShare.anchor = "other-share"
	if err := checkMountedBackupBinding(dir, wrongShare, binding); err == nil {
		t.Fatal("foreign share accepted")
	}
	if err := os.Remove(filepath.Join(root, backupMountMarker)); err != nil {
		t.Fatal(err)
	}
	if err := checkMountedBackupBinding(dir, m, binding); err == nil {
		t.Fatal("missing marker accepted")
	}
	data := bytes.Repeat([]byte("encrypted fixture only"), 10000)
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	name := "backup-" + strings.Repeat("a", 32) + ".rfub"
	if e = writeUniversalExternal(dir, m, name, digest, bytes.NewReader(data)); e != nil {
		t.Fatal(e)
	}
	observed, e := os.ReadFile(filepath.Join(root, name))
	if e != nil || !bytes.Equal(observed, data) {
		t.Fatal(e)
	}
	if e = writeUniversalExternal(dir, m, name, digest, bytes.NewReader(data)); e == nil {
		t.Fatal("overwrite allowed")
	}
	bad := "backup-" + strings.Repeat("b", 32) + ".rfub"
	if e = writeUniversalExternal(dir, m, bad, digest, bytes.NewReader([]byte("wrong"))); e == nil {
		t.Fatal("bad digest published")
	}
	if e = writeUniversalExternal(dir, recoveryMount{mountID: "0"}, bad, digest, bytes.NewReader(data)); e == nil {
		t.Fatal("wrong mount accepted")
	}
	if e = writeUniversalExternal(dir, m, "../"+bad, digest, bytes.NewReader(data)); e == nil {
		t.Fatal("traversal accepted")
	}
	if e = os.Symlink(filepath.Join(root, name), filepath.Join(root, bad)); e != nil {
		t.Fatal(e)
	}
	if e = writeUniversalExternal(dir, m, bad, digest, bytes.NewReader(data)); e == nil {
		t.Fatal("symlink accepted")
	}
	for _, candidate := range []string{"full-" + strings.Repeat("c", 32) + ".rff", "backup-" + strings.Repeat("d", 32) + ".tar.gz"} {
		if err := writeUniversalExternal(dir, m, candidate, digest, bytes.NewReader(data)); err != nil {
			t.Fatalf("write %s: %v", candidate, err)
		}
		var copied bytes.Buffer
		if err := readUniversalExternal(dir, m, candidate, &copied, func() error { return nil }); err != nil || !bytes.Equal(copied.Bytes(), data) {
			t.Fatalf("read %s: %v", candidate, err)
		}
		if strings.HasSuffix(candidate, ".rff") {
			if err := writeUniversalExternal(dir, m, candidate, digest, bytes.NewReader(data)); err != nil {
				t.Fatalf("safe retry %s: %v", candidate, err)
			}
			wrong := sha256.Sum256([]byte("different archive"))
			if err := writeUniversalExternal(dir, m, candidate, hex.EncodeToString(wrong[:]), bytes.NewReader([]byte("different archive"))); err == nil {
				t.Fatalf("replayed conflicting archive %s", candidate)
			}
		} else if err := writeUniversalExternal(dir, m, candidate, digest, bytes.NewReader(data)); err == nil {
			t.Fatalf("overwrite %s", candidate)
		}
	}
	var listing bytes.Buffer
	if err := listUniversalExternal(dir, m, &listing, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var listed []ub.Archive
	if err := json.Unmarshal(listing.Bytes(), &listed); err != nil || len(listed) != 3 {
		t.Fatalf("listing includes wrong files: %v, %v", listed, err)
	}
	for _, entry := range listed {
		if entry.Size != int64(len(data)) || entry.Name == bad {
			t.Fatalf("invalid listed archive: %v", entry)
		}
	}
	binding, err = createMountedBackupBinding(dir, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := retireMountedBackup(dir, m, name, strings.Repeat("0", 64), binding); err == nil {
		t.Fatal("foreign content retired")
	}
	if err := retireMountedBackup(dir, wrongShare, name, digest, binding); err == nil {
		t.Fatal("archive on a different share retired")
	}
	retire := "full-" + strings.Repeat("c", 32) + ".rff"
	if err := retireMountedBackup(dir, m, retire, digest, binding); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, name)); err != nil {
		t.Fatal("unrelated archive was removed", err)
	}
	if err := retireMountedBackup(dir, m, retire, digest, binding); err != nil {
		t.Fatal("retirement replay failed", err)
	}
	if err := os.Remove(filepath.Join(root, backupMountMarker)); err != nil {
		t.Fatal(err)
	}
	entries, e := os.ReadDir(root)
	if e != nil || len(entries) != 3 {
		t.Fatal(entries, e)
	}
	for _, x := range entries {
		if strings.HasPrefix(x.Name(), ".ubr-partial-") {
			t.Fatal("partial remained")
		}
	}
}

func TestUniversalExternalRead(t *testing.T) {
	root := t.TempDir()
	dir, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer dir.Close()
	raw, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", dir.Fd()))
	if e != nil {
		t.Fatal(e)
	}
	var m recoveryMount
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "mnt_id:") {
			m.mountID = strings.TrimSpace(strings.TrimPrefix(line, "mnt_id:"))
		}
	}
	name := "backup-" + strings.Repeat("a", 32) + ".rfub"
	data := []byte("ciphertext fixture")
	if e = os.WriteFile(filepath.Join(root, name), data, 0600); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	checks := 0
	if e = readUniversalExternal(dir, m, name, &out, func() error { checks++; return nil }); e != nil || !bytes.Equal(out.Bytes(), data) || checks != 1 {
		t.Fatal(e, checks)
	}
	if e = readUniversalExternal(dir, m, name, &out, func() error { return errUniversalExport }); e == nil {
		t.Fatal("ignored mount check")
	}
	link := "backup-" + strings.Repeat("b", 32) + ".rfub"
	if e = os.Symlink(filepath.Join(root, name), filepath.Join(root, link)); e != nil {
		t.Fatal(e)
	}
	if e = readUniversalExternal(dir, m, link, &out, func() error { return nil }); e == nil {
		t.Fatal("symlink accepted")
	}
	if e = readUniversalExternal(dir, recoveryMount{mountID: "0"}, name, &out, func() error { return nil }); e == nil {
		t.Fatal("wrong mount accepted")
	}
}

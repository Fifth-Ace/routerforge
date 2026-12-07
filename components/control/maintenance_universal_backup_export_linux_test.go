//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	entries, e := os.ReadDir(root)
	if e != nil || len(entries) != 2 {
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

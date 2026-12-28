//go:build linux

package universalbackup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCurrentLinkManifestRepairsBusyBoxTopology(t *testing.T) {
	rootPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootPath, "opt", "bin", "usr"), 0755); err != nil {
		t.Fatal(err)
	}
	busybox := filepath.Join(rootPath, "opt", "bin", "busybox")
	if err := os.WriteFile(busybox, []byte("busybox"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sh", "ash", "ls", "cp", "chmod", "ln", "cat"} {
		if err := os.Symlink("/opt/bin/busybox", filepath.Join(rootPath, "opt", "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(busybox, filepath.Join(rootPath, "opt", "bin", "busybox-hard")); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	mount, err := mountID(root)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := currentLinkManifest(root, mount)
	if err != nil || len(manifest) != 8 {
		t.Fatalf("manifest: %d %v", len(manifest), err)
	}
	if err := os.Remove(filepath.Join(rootPath, "opt", "bin", "sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rootPath, "opt", "bin", "ls")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "opt", "bin", "ls"), []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rootPath, "opt", "bin", "busybox-hard")); err != nil {
		t.Fatal(err)
	}
	if err := currentRestoreLinkManifest(root, mount, manifest); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sh", "ash", "ls", "cp", "chmod", "ln", "cat"} {
		got, err := os.Readlink(filepath.Join(rootPath, "opt", "bin", name))
		if err != nil || got != "/opt/bin/busybox" {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	busyboxInfo, err := os.Stat(busybox)
	if err != nil {
		t.Fatal(err)
	}
	hardInfo, err := os.Stat(filepath.Join(rootPath, "opt", "bin", "busybox-hard"))
	if err != nil || !os.SameFile(busyboxInfo, hardInfo) {
		t.Fatalf("hardlink was not restored: %v", err)
	}
}

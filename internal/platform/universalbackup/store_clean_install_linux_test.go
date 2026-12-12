//go:build linux

package universalbackup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUniversalStorageCleanInstall(t *testing.T) {
	root := t.TempDir()
	varDir := filepath.Join(root, "var")
	if err := os.Mkdir(varDir, 0755); err != nil {
		t.Fatal(err)
	}
	s := Store{Root: root, Dir: filepath.Join(varDir, "lib/routerforge/universal-backup")}
	if rows, err := s.LoadStorageProfiles(); err != nil || len(rows) != 0 {
		t.Fatal("read-only initial profile list", err)
	}
	if _, err := os.Stat(filepath.Join(varDir, "lib")); !os.IsNotExist(err) {
		t.Fatal("read-only list created a directory", err)
	}
	id := strings.Repeat("a", 64)
	secret := []byte("fixture-only-credential")
	sealed, err := s.SealStorageCredential(id, secret)
	if err != nil {
		t.Fatal("first credential on clean Entware", err)
	}
	profile := StorageProfile{ID: id, Name: "NAS", Kind: "smb-native", Binding: strings.Repeat("b", 64), Checked: time.Now().UTC(), SMB: &SMBEndpoint{Host: "192.0.2.1", Port: 445, Share: "Backups", User: "fixture", SealedCredential: sealed}}
	if err := s.SaveStorageProfiles([]StorageProfile{profile}); err != nil {
		t.Fatal("first storage profile", err)
	}
	rows, err := s.LoadStorageProfiles()
	if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].SMB == nil {
		t.Fatal("reload storage profile", err)
	}
	plain, err := s.OpenStorageCredential(id, rows[0].SMB.SealedCredential)
	defer clear(plain)
	if err != nil || !bytes.Equal(plain, secret) {
		t.Fatal("credential roundtrip", err)
	}
	for path, mode := range map[string]os.FileMode{s.Dir: 0700, filepath.Join(s.Dir, storageCredentialKey): 0600, filepath.Join(s.Dir, storageProfilesFile): 0600} {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != mode {
			t.Fatal("private storage mode", filepath.Base(path), err)
		}
	}
	for _, name := range []string{storageProfilesFile, storageCredentialKey} {
		raw, err := os.ReadFile(filepath.Join(s.Dir, name))
		if err != nil || bytes.Contains(raw, secret) {
			t.Fatal("plaintext credential or read error", name, err)
		}
	}
	// Repeat initialization must preserve the existing encryption key and profile.
	if _, err := s.SealStorageCredential(strings.Repeat("c", 64), secret); err != nil {
		t.Fatal(err)
	}
	plain2, err := s.OpenStorageCredential(id, sealed)
	defer clear(plain2)
	if err != nil || !bytes.Equal(plain2, secret) {
		t.Fatal("original key changed", err)
	}
}

func TestUniversalStorageCleanInstallRejectsUnsafeParents(t *testing.T) {
	for _, kind := range []string{"symlink", "regular-file", "writable-parent", "insecure-leaf"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			parent := filepath.Join(root, "var")
			store := Store{Root: root, Dir: filepath.Join(parent, "lib/routerforge/universal-backup")}
			switch kind {
			case "symlink":
				if err := os.Symlink(outside, parent); err != nil {
					t.Fatal(err)
				}
			case "regular-file":
				if err := os.WriteFile(parent, []byte("preserve"), 0600); err != nil {
					t.Fatal(err)
				}
			case "writable-parent":
				if err := os.Mkdir(parent, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(parent, 0777); err != nil {
					t.Fatal(err)
				}
			case "insecure-leaf":
				if err := os.MkdirAll(store.Dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(store.Dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.SealStorageCredential(strings.Repeat("a", 64), []byte("fixture")); err == nil {
				t.Fatal("unsafe store accepted")
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatal("outside tree modified", err)
			}
			if kind == "writable-parent" {
				if _, err := os.Stat(filepath.Join(parent, "lib")); !os.IsNotExist(err) {
					t.Fatal("unsafe parent modified", err)
				}
			}
			if kind == "insecure-leaf" {
				if st, err := os.Stat(store.Dir); err != nil || st.Mode().Perm() != 0755 {
					t.Fatal("existing mode changed", err)
				}
			}
		})
	}
}

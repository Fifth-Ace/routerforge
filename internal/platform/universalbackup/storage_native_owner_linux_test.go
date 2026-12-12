//go:build linux

package universalbackup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Run in the existing root-owned RFF CI acceptance as well as ordinary tests.
func TestCurrentReviewNativeStorageOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root required to reproduce native Entware ownership")
	}
	for _, existing := range []bool{false, true} {
		name := "new-store"
		if existing {
			name = "restored-store"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			parent := filepath.Join(root, "var")
			if err := os.Mkdir(parent, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(parent, 1001, 1001); err != nil {
				t.Fatal(err)
			}
			s := Store{Root: root, Dir: filepath.Join(parent, "lib/routerforge/universal-backup")}
			if existing {
				if err := os.MkdirAll(s.Dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			id := strings.Repeat("a", 64)
			secret := []byte("fixture-only-credential")
			sealed, err := s.SealStorageCredential(id, secret)
			if err != nil {
				t.Fatal("save credential under native-owned var", err)
			}
			profile := StorageProfile{ID: id, Name: "NAS", Kind: "smb-native", Binding: strings.Repeat("b", 64), Checked: time.Now().UTC(), SMB: &SMBEndpoint{Host: "192.0.2.1", Port: 445, Share: "Backups", User: "fixture", SealedCredential: sealed}}
			if err := s.SaveStorageProfiles([]StorageProfile{profile}); err != nil {
				t.Fatal(err)
			}
			rows, err := s.LoadStorageProfiles()
			if err != nil || len(rows) != 1 || rows[0].SMB == nil {
				t.Fatal("reload profile", err)
			}
			plain, err := s.OpenStorageCredential(id, rows[0].SMB.SealedCredential)
			defer clear(plain)
			if err != nil || !bytes.Equal(plain, secret) {
				t.Fatal("credential roundtrip", err)
			}
			st, err := os.Stat(parent)
			if err != nil {
				t.Fatal(err)
			}
			if st.Sys().(*syscall.Stat_t).Uid != 1001 || st.Mode().Perm() != 0755 {
				t.Fatal("native directory modified")
			}
			for p, mode := range map[string]os.FileMode{s.Dir: 0700, filepath.Join(s.Dir, storageCredentialKey): 0600, filepath.Join(s.Dir, storageProfilesFile): 0600} {
				st, err := os.Stat(p)
				if err != nil || st.Mode().Perm() != mode || st.Sys().(*syscall.Stat_t).Uid != 0 {
					t.Fatal("private storage metadata", p, err)
				}
			}
		})
	}
}

func TestFullStorageCredentialPairExclusions(t *testing.T) {
	root := t.TempDir()
	s := Store{Root: root, Dir: filepath.Join(root, "backups")}
	if err := os.Mkdir(s.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{storageProfilesFile, storageCredentialKey, "profiles.json", "schedules.json", "scratch"} {
		if err := os.WriteFile(filepath.Join(s.Dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, encrypted := range []bool{false, true} {
		paths, err := s.fullExclusions(encrypted)
		if err != nil {
			t.Fatal(err)
		}
		excluded := map[string]bool{}
		for _, p := range paths {
			excluded[p] = true
		}
		for _, name := range []string{storageProfilesFile, storageCredentialKey, "schedules.json"} {
			if excluded["opt/backups/"+name] == encrypted {
				t.Fatalf("credential policy: encrypted=%v name=%s", encrypted, name)
			}
		}
		if excluded["opt/backups/profiles.json"] || !excluded["opt/backups/scratch"] {
			t.Fatal("unrelated exclusions changed", paths)
		}
	}
}

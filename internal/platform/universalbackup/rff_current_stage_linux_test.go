//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

func TestCurrentStageRFFRealEngine(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root for numeric metadata")
	}
	for _, enc := range []bool{false, true} {
		t.Run(map[bool]string{true: "encrypted", false: "plain"}[enc], func(t *testing.T) {
			ctx := context.Background()
			source := t.TempDir()
			livePath := t.TempDir()
			files := map[string]string{"etc/init.d/rc.unslung": "#!/bin/sh\n# test startup\n", "bin/opkg": "fixture opkg", "lib/opkg/status": "fixture packages", "etc/app.conf": "restored"}
			for n, b := range files {
				p := filepath.Join(source, n)
				if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(p, []byte(b), 0755); e != nil {
					t.Fatal(e)
				}
				if e := os.Chmod(p, 0755); e != nil {
					t.Fatal(e)
				}
			}
			for _, n := range []string{"etc", "etc/init.d", "bin", "lib", "lib/opkg"} {
				if e := os.Chmod(filepath.Join(source, n), 0755); e != nil {
					t.Fatal(e)
				}
			}
			if e := os.Mkdir(filepath.Join(source, "lost+found"), 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(filepath.Join(livePath, "untouched"), []byte("old"), 0600); e != nil {
				t.Fatal(e)
			}
			root, e := openRoot(source)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			f, e := os.CreateTemp(t.TempDir(), "archive-")
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			key := ""
			if enc {
				key = strings.Repeat("ab", 32)
			}
			captured, e := captureRFF(ctx, root, f, key, fb.Options{Budget: fb.Budget{Bytes: 64 << 20, Entries: 1024, Metadata: 8 << 20}}, nil, RFFOptions{Encrypted: enc})
			if e != nil {
				t.Fatal(e)
			}
			if e = f.Sync(); e != nil {
				t.Fatal(e)
			}
			live, e := os.Open(livePath)
			if e != nil {
				t.Fatal(e)
			}
			defer live.Close()
			journal := bytes.Repeat([]byte{0xcd}, 32)
			t.Run("truncated archive remains private", func(t *testing.T) {
				raw, err := os.ReadFile(f.Name())
				if err != nil {
					t.Fatal(err)
				}
				badName := filepath.Join(t.TempDir(), "truncated.rff")
				if err = os.WriteFile(badName, raw[:len(raw)-1], 0600); err != nil {
					t.Fatal(err)
				}
				bad, err := os.Open(badName)
				if err != nil {
					t.Fatal(err)
				}
				defer bad.Close()
				target, err := os.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer target.Close()
				if _, err = stageCurrentRFF(ctx, target, bad, key, journal, func() error { return nil }, nil); err == nil {
					t.Fatal("truncated archive was accepted")
				}
				for _, path := range []string{"etc", filepath.Join(currentSwapWork, currentStageReceipt)} {
					if _, err = os.Lstat(filepath.Join(target.Name(), path)); !os.IsNotExist(err) {
						t.Fatalf("unexpected publication of %q: %v", path, err)
					}
				}
			})
			got, e := stageCurrentRFF(ctx, live, f, key, journal, func() error { return nil }, nil)
			if e != nil || got.SHA256 != captured.SHA256 {
				t.Fatalf("stage: %+v %v", got, e)
			}
			l, e := currentSwapOpenLayout(live)
			if e != nil {
				t.Fatal(e)
			}
			defer l.close()
			var receipt currentStagePlan
			if e = currentSwapLoad(l.work, currentStageReceipt, journal, &receipt); e != nil || receipt.ArchiveDigest != captured.SHA256 || receipt.Fingerprint == "" {
				t.Fatal("ready receipt", receipt, e)
			}
			for n, b := range files {
				raw, e := os.ReadFile(filepath.Join(livePath, currentSwapWork, "opt", n))
				if e != nil || string(raw) != b {
					t.Fatal(n, e)
				}
			}
			raw, e := os.ReadFile(filepath.Join(livePath, "untouched"))
			if e != nil || string(raw) != "old" {
				t.Fatal("live tree changed", e)
			}
			if _, e = os.Lstat(filepath.Join(livePath, "etc")); !os.IsNotExist(e) {
				t.Fatal("live etc activated", e)
			}
			if _, e = stageCurrentRFF(ctx, live, f, key, journal, func() error { return nil }, nil); e == nil {
				t.Fatal("existing transaction replaced")
			}
		})
	}
}

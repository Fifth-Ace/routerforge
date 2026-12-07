//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const nativeFixture = "hostname TestRouter\n!\ninterface Home\n    description confidential-test-value\n!\n"

func TestRouterCaptureNativeAndMixed(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "mixed"}[mixed], func(t *testing.T) {
			ctx := context.Background()
			s, p := fixture(t)
			key := strings.Repeat("ab", 32)
			var paths []string
			if mixed {
				paths = []string{p}
			}
			called := 0
			r, e := s.CaptureRouterEncrypted(ctx, paths, key, func(context.Context) ([]byte, error) { called++; return []byte(nativeFixture), nil }, nil)
			if e != nil || called != 1 || !Encrypted(r.Archive.Name) {
				t.Fatal(r, e, called)
			}
			raw, e := os.ReadFile(filepath.Join(s.Dir, r.Archive.Name))
			if e != nil || bytes.Contains(raw, []byte("confidential-test-value")) {
				t.Fatal("ciphertext", e)
			}
			_, m, e := s.Inspect(ctx, r.Archive.Name, key)
			if e != nil || m.Schema != 2 || m.Entries[len(m.Entries)-1].Path != NativeConfigPath {
				t.Fatal(m, e)
			}
			if _, _, e = s.Inspect(ctx, r.Archive.Name, strings.Repeat("cd", 32)); e == nil {
				t.Fatal("wrong key")
			}
			for _, all := range []bool{false, true} {
				selected := []string{NativeConfigPath}
				if all {
					selected = nil
				}
				stage, e := s.RestoreStage(ctx, r.Archive.Name, key, r.SHA256, selected, all, nil)
				if e != nil {
					t.Fatal(e)
				}
				native, e := os.ReadFile(filepath.Join(stage.Directory, NativeConfigPath))
				if e != nil || string(native) != nativeFixture {
					t.Fatal("extracted native data", e)
				}
				if _, e = s.PreviewApply(ctx, filepath.Base(stage.Directory)); e == nil {
					t.Fatal("native file accepted for live apply")
				}
				if mixed && all {
					b, e := os.ReadFile(filepath.Join(stage.Directory, "opt/etc/service/config"))
					if e != nil || string(b) != "secret config" {
						t.Fatal("mixed extraction", e)
					}
				}
			}
			// Cross-store import checks the exact same encrypted format.
			dst, _ := fixture(t)
			if _, e = dst.ImportReader(ctx, r.Archive.Name, key, bytes.NewReader(raw), nil); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestRouterCaptureFailClosed(t *testing.T) {
	ctx := context.Background()
	s, _ := fixture(t)
	key := strings.Repeat("ab", 32)
	for _, data := range []string{"", "Error: rejected\n", "hostname test\nerror: truncated\n", "hostname test", "hostname test\n\x00\n", "hostname test\n" + strings.Repeat("x", MaxNativeConfigBytes) + "\n"} {
		if _, e := s.CaptureRouterEncrypted(ctx, nil, key, func(context.Context) ([]byte, error) { return []byte(data), nil }, nil); !errors.Is(e, ErrNativeConfig) {
			t.Fatal("bad native accepted", e)
		}
	}
	if _, e := s.CaptureRouterEncrypted(ctx, nil, "", func(context.Context) ([]byte, error) { t.Fatal("read before valid key"); return nil, nil }, nil); !errors.Is(e, ErrEncryption) {
		t.Fatal(e)
	}
	if _, e := s.CaptureRouterEncrypted(ctx, nil, key, func(context.Context) ([]byte, error) { return nil, ErrNativeConfig }, nil); !errors.Is(e, ErrNativeConfig) {
		t.Fatal(e)
	}
	rows, e := s.List()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if names, e := os.ReadDir(s.Dir); e != nil || len(names) != 0 {
		t.Fatal("temporary artifact", names, e)
	}
	var plain bytes.Buffer
	if _, e = captureArchive(ctx, &plain, s.Root, s.Dir, nil, []byte(nativeFixture), nil); e != nil {
		t.Fatal(e)
	}
	if _, e = Verify(ctx, bytes.NewReader(plain.Bytes())); e == nil {
		t.Fatal("plaintext native verified")
	}
	if _, e = s.ImportReader(ctx, "test.tar.gz", "", bytes.NewReader(plain.Bytes()), nil); e == nil {
		t.Fatal("plaintext native imported")
	}
}

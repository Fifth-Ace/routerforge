//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

func TestRFFV2RoundTrip(t *testing.T) {
	s, budget, key, native := fullFixture(t)
	random := make([]byte, 256<<10)
	_, _ = rand.New(rand.NewSource(2)).Read(random)
	if err := os.WriteFile(filepath.Join(s.Root, "random"), random, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Root, "empty"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(s.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"fast", "balanced", "maximum"} {
		for _, encrypted := range []bool{false, true} {
			mode := "plain"
			activeKey := ""
			if encrypted {
				mode, activeKey = "encrypted", key
			}
			t.Run(name+"/"+mode, func(t *testing.T) {
				ctx := context.Background()
				var dst bytes.Buffer
				want, err := captureRFF(ctx, root, &dst, activeKey, fb.Options{Budget: budget, Native: native}, nil, RFFOptions{Profile: name, Encrypted: encrypted})
				if err != nil {
					t.Fatal(err)
				}
				got, err := FullVerify(ctx, bytes.NewReader(dst.Bytes()), activeKey, budget, nil)
				if err != nil || got != want || got.Format.Version != 2 || got.Format.Profile != name || got.Format.Encrypted != encrypted {
					t.Fatalf("roundtrip = %+v, %v; want %+v", got, err, want)
				}
				if encrypted {
					if _, err := FullVerify(ctx, bytes.NewReader(dst.Bytes()), strings.Repeat("cd", 32), budget, nil); !errors.Is(err, ErrEncryption) {
						t.Fatalf("wrong key: %v", err)
					}
				}
				for label, mutate := range map[string]func([]byte) []byte{
					"magic":     func(v []byte) []byte { v[0] ^= 1; return v },
					"version":   func(v []byte) []byte { v[len(rffMagic)]++; return v },
					"payload":   func(v []byte) []byte { v[len(v)/2] ^= 1; return v },
					"truncated": func(v []byte) []byte { return v[:len(v)-1] },
					"trailing":  func(v []byte) []byte { return append(v, 0) },
				} {
					t.Run(label, func(t *testing.T) {
						_, err := FullVerify(ctx, bytes.NewReader(mutate(bytes.Clone(dst.Bytes()))), activeKey, budget, nil)
						if err == nil || (label == "version" && !errors.Is(err, ErrRFFVersion)) {
							t.Fatalf("invalid archive result: %v", err)
						}
					})
				}
			})
		}
	}
}

func TestRFFPlainCaptureOmitsScheduledKeys(t *testing.T) {
	s, budget, _, native := fullFixture(t)
	if err := os.WriteFile(filepath.Join(s.Dir, "schedules.json"), []byte("secret schedule fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	created, err := s.captureFullRFF(ctx, "", native, budget, nil, RFFOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.FullPreview(ctx, created.Archive.Name, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range preview.Sample {
		if entry.Path == "opt/backups/schedules.json" {
			if entry.Kind != "excluded" || entry.Size != 0 {
				t.Fatalf("plaintext exposes scheduled keys: %+v", entry)
			}
			return
		}
	}
	t.Fatal("omission record not found")
}

func TestRFFLegacyImportPreviewAndStage(t *testing.T) {
	s, budget, key, native := fullFixture(t)
	ctx := context.Background()
	if err := os.Mkdir(filepath.Join(s.Root, "tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.Open(s.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var out bytes.Buffer
	w, err := newEnvelopeWriter(&out, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fb.Capture(ctx, root, w, fb.Options{Budget: budget, Native: native, Exclude: []string{"opt/tmp"}}); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	format, stream, err := DetectBackupUpload(bytes.NewReader(out.Bytes()), key)
	if err != nil || format != "rff" {
		t.Fatalf("detect legacy: %q, %v", format, err)
	}
	imported, err := s.FullImportExact(ctx, stream, key, int64(out.Len()), nil)
	if err != nil || imported.Format.Version != 1 {
		t.Fatalf("legacy import: %+v, %v", imported, err)
	}
	checked, preview, err := s.FullPreview(ctx, imported.Archive.Name, key, nil)
	if err != nil || !preview.ExcludedTmp || checked.SHA256 != imported.SHA256 {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	if _, _, err := s.FullStage(ctx, imported.Archive.Name, key, strings.Repeat("0", 64), nil); err == nil {
		t.Fatal("staging accepted a different digest")
	}
	// Completed stages are independent, and must not bar a new recovery.
	for i := 0; i < 4; i++ {
		if _, _, err := s.FullStage(ctx, imported.Archive.Name, key, checked.SHA256, nil); err != nil {
			t.Fatal(err)
		}
	}
	_, stage, err := s.FullStage(ctx, imported.Archive.Name, key, checked.SHA256, nil)
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(s.Dir, fullSubdir, stage, "opt")
	if contents, err := os.ReadFile(filepath.Join(staged, "app")); err != nil || string(contents) != "data" {
		t.Fatalf("staged regular file: %q, %v", contents, err)
	}
	for _, name := range []string{"tmp", "alias"} {
		if _, err := os.Lstat(filepath.Join(staged, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected staged entry %s: %v", name, err)
		}
	}
}

func TestRFFLocalImportDetectsRenamedArchive(t *testing.T) {
	s, budget, key, native := fullFixture(t)
	ctx := context.Background()
	created, err := s.captureFullRFF(ctx, key, native, budget, nil, RFFOptions{Encrypted: true})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.FullOpen(created.Archive.Name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(s.Root, "renamed.tar.gz")
	if err = os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.ImportLocalDetected(ctx, source, "", nil, nil); !errors.Is(err, ErrEncryption) {
		t.Fatalf("renamed encrypted archive without key: %v", err)
	}
	_, result, err := s.ImportLocalDetected(ctx, source, key, nil, nil)
	if err != nil || result.SHA256 != created.SHA256 || result.Archive.Name == created.Archive.Name {
		t.Fatalf("local import: %+v, %v", result, err)
	}
}
func BenchmarkRFFCompression(b *testing.B) {
	rootPath := b.TempDir()
	data := make([]byte, 2<<20)
	_, _ = rand.New(rand.NewSource(42)).Read(data)
	if err := os.WriteFile(filepath.Join(rootPath, "data.bin"), data, 0600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "data.txt"), bytes.Repeat([]byte("RouterForge fixture\n"), 100000), 0600); err != nil {
		b.Fatal(err)
	}
	root, err := os.Open(rootPath)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	ctx := context.Background()
	budget := fb.Budget{Bytes: 16 << 20, Metadata: 1 << 20, Entries: 1024}
	for _, name := range []string{"tar.gz", "fast", "balanced", "maximum"} {
		var out bytes.Buffer
		create := func(w io.Writer) error {
			if name == "tar.gz" {
				_, err := fb.Capture(ctx, root, w, fb.Options{Budget: budget})
				return err
			}
			_, err := captureRFF(ctx, root, w, "", fb.Options{Budget: budget}, nil, RFFOptions{Profile: name})
			return err
		}
		if err := create(&out); err != nil {
			b.Fatal(err)
		}
		b.Run(name+"/create", func(b *testing.B) {
			b.ReportAllocs()
			b.ReportMetric(float64(out.Len()), "archive-bytes")
			for i := 0; i < b.N; i++ {
				if err := create(io.Discard); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(name+"/decode", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if name == "tar.gz" {
					_, err := fb.Verify(ctx, bytes.NewReader(out.Bytes()), budget, nil)
					if err != nil {
						b.Fatal(err)
					}
				} else if _, err := FullVerify(ctx, bytes.NewReader(out.Bytes()), "", budget, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUniversalImportAndStage(t *testing.T) {
	for _, enc := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "encrypted"}[enc], func(t *testing.T) {
			s, p := fixture(t)
			ctx := context.Background()
			key := ""
			ext := ".tar.gz"
			if enc {
				key = testKey
				ext = ".rfub"
			}
			if e := os.WriteFile(filepath.Join(p, "second"), []byte("second"), 0755); e != nil {
				t.Fatal(e)
			}
			var raw bytes.Buffer
			var dst io.Writer = &raw
			var envelope *envelopeWriter
			if enc {
				var e error
				envelope, e = newEnvelopeWriter(dst, key)
				if e != nil {
					t.Fatal(e)
				}
				dst = envelope
			}
			if _, e := Capture(ctx, dst, s.Root, s.Dir, []string{p}, nil); e != nil {
				t.Fatal(e)
			}
			if envelope != nil {
				if e := envelope.Close(); e != nil {
					t.Fatal(e)
				}
			}
			source := filepath.Join(s.Root, "import"+ext)
			if e := os.WriteFile(source, raw.Bytes(), 0600); e != nil {
				t.Fatal(e)
			}
			r, e := s.ImportLocal(ctx, source, key, nil)
			if e != nil {
				t.Fatal(e)
			}
			h := sha256.Sum256(raw.Bytes())
			if r.SHA256 != hex.EncodeToString(h[:]) {
				t.Fatal("wrong digest")
			}
			inspected, m, e := s.Inspect(ctx, r.Archive.Name, key)
			if e != nil || len(m.Entries) != 3 || inspected.SHA256 != r.SHA256 {
				t.Fatal(inspected, m, e)
			}
			if e = os.WriteFile(filepath.Join(p, "config"), []byte("live changed"), 0600); e != nil {
				t.Fatal(e)
			}
			chosen := []string{"opt/etc/service/config"}
			for _, bad := range []struct {
				digest string
				paths  []string
				all    bool
			}{{strings.Repeat("a", 64), chosen, false}, {r.SHA256, []string{"opt/../etc"}, false}, {r.SHA256, []string{"opt/nope"}, false}, {r.SHA256, chosen, true}} {
				if _, e = s.RestoreStage(ctx, r.Archive.Name, key, bad.digest, bad.paths, bad.all, nil); e == nil {
					t.Fatal("accepted bad plan", bad)
				}
			}
			if enc {
				if _, e = s.RestoreStage(ctx, r.Archive.Name, strings.Repeat("a", 64), r.SHA256, chosen, false, nil); e == nil {
					t.Fatal("wrong key")
				}
			}
			recovered, e := s.RestoreStage(ctx, r.Archive.Name, key, r.SHA256, chosen, false, nil)
			if e != nil {
				t.Fatal(e)
			}
			got, e := os.ReadFile(filepath.Join(recovered.Directory, "opt/etc/service/config"))
			if e != nil || string(got) != "secret config" {
				t.Fatal(string(got), e)
			}
			if _, e = os.Stat(filepath.Join(recovered.Directory, "opt/etc/service/second")); !os.IsNotExist(e) {
				t.Fatal("unselected file extracted", e)
			}
			got, e = os.ReadFile(filepath.Join(p, "config"))
			if e != nil || string(got) != "live changed" {
				t.Fatal("live overwritten", e)
			}
			all, e := s.RestoreStage(ctx, r.Archive.Name, key, r.SHA256, nil, true, nil)
			if e != nil {
				t.Fatal(e)
			}
			st, e := os.Stat(filepath.Join(all.Directory, "opt/etc/service/second"))
			if e != nil || st.Mode().Perm() != 0600 {
				t.Fatal(st, e)
			}
			if _, e = os.Stat(source); e != nil {
				t.Fatal("source removed", e)
			}
			if _, e = s.ImportReader(ctx, "bad"+ext, key, bytes.NewReader(raw.Bytes()[:raw.Len()-1]), nil); e == nil {
				t.Fatal("truncated import accepted")
			}
			if e = os.Symlink(source, filepath.Join(s.Root, "link"+ext)); e != nil {
				t.Fatal(e)
			}
			if _, e = s.ImportLocal(ctx, filepath.Join(s.Root, "link"+ext), key, nil); e == nil {
				t.Fatal("symlink import accepted")
			}
			c, cancel := context.WithCancel(ctx)
			cancel()
			if _, e = s.ImportReader(c, "cancel"+ext, key, bytes.NewReader(raw.Bytes()), nil); !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
			rows, e := os.ReadDir(s.Dir)
			if e != nil {
				t.Fatal(e)
			}
			staged := 0
			for _, v := range rows {
				if strings.HasPrefix(v.Name(), ".import-") || strings.HasPrefix(v.Name(), ".restore-") {
					t.Fatal("partial remained", v.Name())
				}
				if strings.HasPrefix(v.Name(), "recovery-") {
					staged++
				}
			}
			if staged != 2 {
				t.Fatal(staged)
			}
		})
	}
}

func TestUniversalRestoreRejectsInvalidTree(t *testing.T) {
	s, _ := fixture(t)
	for _, paths := range [][]string{{"opt/a", "opt/a/b"}, {"opt"}, {"opt/../../outside"}} {
		var raw bytes.Buffer
		gz := gzip.NewWriter(&raw)
		tw := tar.NewWriter(gz)
		m := Manifest{Schema: 1, Paths: []string{"/opt"}}
		for _, name := range paths {
			data := []byte("x")
			h := sha256.Sum256(data)
			if e := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Typeflag: tar.TypeReg, Size: 1}); e != nil {
				t.Fatal(e)
			}
			if _, e := tw.Write(data); e != nil {
				t.Fatal(e)
			}
			m.Entries = append(m.Entries, Entry{Path: name, Size: 1, Mode: 0600, SHA256: hex.EncodeToString(h[:])})
			m.Bytes++
		}
		data, _ := json.Marshal(m)
		if e := tw.WriteHeader(&tar.Header{Name: manifestName, Mode: 0600, Typeflag: tar.TypeReg, Size: int64(len(data))}); e != nil {
			t.Fatal(e)
		}
		if _, e := tw.Write(data); e != nil {
			t.Fatal(e)
		}
		if e := tw.Close(); e != nil {
			t.Fatal(e)
		}
		if e := gz.Close(); e != nil {
			t.Fatal(e)
		}
		if _, e := s.ImportReader(context.Background(), "invalid.tar.gz", "", bytes.NewReader(raw.Bytes()), nil); e == nil {
			t.Fatal("invalid tree accepted", paths)
		}
	}
}

func TestImportReaderExactRejectsValidShortArchive(t *testing.T) {
	s, p := fixture(t)
	var raw bytes.Buffer
	if _, e := Capture(context.Background(), &raw, s.Root, s.Dir, []string{p}, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ImportReaderExact(context.Background(), "upload.tar.gz", "", bytes.NewReader(raw.Bytes()), int64(raw.Len())+1, nil); e == nil {
		t.Fatal("valid prefix published as short upload")
	}
	if _, e := s.ImportReaderExact(context.Background(), "upload.tar.gz", "", bytes.NewReader(raw.Bytes()), int64(raw.Len())-1, nil); e == nil {
		t.Fatal("accepted upload exceeding declared archive length")
	}
	rows, e := s.List()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if _, e := s.ImportReaderExact(context.Background(), "upload.tar.gz", "", bytes.NewReader(raw.Bytes()), int64(raw.Len()), nil); e != nil {
		t.Fatal(e)
	}
}

//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func fixture(t *testing.T) (Store, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "var/lib/routerforge/universal-backup")
	if e := os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(root, "etc/service")
	if e := os.MkdirAll(p, 0750); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "config"), []byte("secret config"), 0600); e != nil {
		t.Fatal(e)
	}
	return Store{root, dir}, p
}
func TestUniversalCaptureVerify(t *testing.T) {
	s, p := fixture(t)
	outside := filepath.Join(t.TempDir(), "private")
	os.WriteFile(outside, []byte("OUTSIDE SECRET"), 0600)
	if e := os.Symlink(outside, filepath.Join(p, "link")); e != nil {
		t.Fatal(e)
	}
	if e := syscall.Mkfifo(filepath.Join(p, "fifo"), 0600); e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	m, e := Capture(context.Background(), &buf, s.Root, s.Dir, []string{p}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if m.Bytes != 13 || m.Skipped != 2 || len(m.Entries) != 2 {
		t.Fatalf("manifest %+v", m)
	}
	verified, e := Verify(context.Background(), bytes.NewReader(buf.Bytes()))
	if e != nil || verified.Bytes != m.Bytes || verified.Skipped != 2 {
		t.Fatal(verified, e)
	}
	gz, e := gzip.NewReader(bytes.NewReader(buf.Bytes()))
	if e != nil {
		t.Fatal(e)
	}
	raw, e := io.ReadAll(gz)
	if e != nil || bytes.Contains(raw, []byte("OUTSIDE SECRET")) {
		t.Fatal("escaped root", e)
	}
	for _, bad := range [][]byte{buf.Bytes()[:buf.Len()-3], append(append([]byte{}, buf.Bytes()...), 0), append(append([]byte{}, buf.Bytes()...), buf.Bytes()...)} {
		if _, e = Verify(context.Background(), bytes.NewReader(bad)); e == nil {
			t.Fatal("accepted broken or appended stream")
		}
	}
}
func TestUniversalPathsAndCancellation(t *testing.T) {
	s, p := fixture(t)
	for _, bad := range []string{"/etc/passwd", p + "/../service", p + "/", s.Dir, s.Dir + "/x", p + "\n"} {
		if _, e := Normalize(s.Root, []string{bad}, s.Dir); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	paths, e := Normalize(s.Root, []string{p, p + "-other", p + "/config", p}, s.Dir)
	if e != nil || len(paths) != 2 {
		t.Fatal(paths, e)
	}
	if e = os.Symlink("/etc", filepath.Join(p, "escape")); e != nil {
		t.Fatal(e)
	}
	if _, e = Capture(context.Background(), io.Discard, s.Root, s.Dir, []string{filepath.Join(p, "escape/passwd")}, nil); e == nil {
		t.Fatal("followed symlink")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = Capture(ctx, io.Discard, s.Root, s.Dir, []string{p}, nil); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
func TestUniversalManifestTamper(t *testing.T) {
	s, p := fixture(t)
	var b bytes.Buffer
	m, e := Capture(context.Background(), &b, s.Root, s.Dir, []string{p}, nil)
	if e != nil {
		t.Fatal(e)
	}
	m.Entries[1].SHA256 = strings.Repeat("0", 64)
	var bad bytes.Buffer
	g := gzip.NewWriter(&bad)
	w := tar.NewWriter(g)
	reader, _ := gzip.NewReader(bytes.NewReader(b.Bytes()))
	r := tar.NewReader(reader)
	for {
		h, e := r.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
		body, _ := io.ReadAll(r)
		if h.Name == manifestName {
			body, _ = json.Marshal(m)
			h.Size = int64(len(body))
		}
		if e = w.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write(body); e != nil {
			t.Fatal(e)
		}
	}
	w.Close()
	g.Close()
	if _, e = Verify(context.Background(), bytes.NewReader(bad.Bytes())); e == nil {
		t.Fatal("accepted forged digest")
	}
}
func TestUniversalStoreLifecycle(t *testing.T) {
	s, p := fixture(t)
	if rows, e := s.List(); e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if e := s.SaveProfile(Profile{"test", "Service", []string{p}}, false); e != nil {
		t.Fatal(e)
	}
	profiles, e := s.Profiles()
	if e != nil || len(profiles) != 1 || profiles[0].ID != "test" {
		t.Fatal(profiles, e)
	}
	result, e := s.Capture(context.Background(), []string{s.Root}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if result.Excluded != 1 || result.Skipped != 0 || len(result.SHA256) != 64 {
		t.Fatal(result)
	}
	f, e := s.Open(result.Archive.Name)
	if e != nil {
		t.Fatal(e)
	}
	st, _ := f.Stat()
	f.Close()
	if st.Mode().Perm() != 0600 {
		t.Fatal(st.Mode())
	}
	rows, e := s.List()
	if e != nil || len(rows) != 1 {
		t.Fatal(rows, e)
	}
	again, e := s.Verify(context.Background(), result.Archive.Name)
	if e != nil || again.SHA256 != result.SHA256 {
		t.Fatal(again, e)
	}
	if _, e = s.Open("../profiles.json"); e == nil {
		t.Fatal("traversal")
	}
	if e = s.Delete(result.Archive.Name); e != nil {
		t.Fatal(e)
	}
	if e = s.SaveProfile(Profile{ID: "test"}, true); e != nil {
		t.Fatal(e)
	}
	rows, e = s.List()
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	profiles, e = s.Profiles()
	if e != nil || len(profiles) != 0 {
		t.Fatal(profiles, e)
	}
}
func TestUniversalPackageInventory(t *testing.T) {
	s, p := fixture(t)
	opkg := filepath.Join(s.Root, "lib/opkg")
	if e := os.MkdirAll(filepath.Join(opkg, "info"), 0700); e != nil {
		t.Fatal(e)
	}
	status := "Package: app\nVersion: 1.2\nStatus: install ok installed\n\nPackage: absent\nStatus: deinstall ok config-files\n"
	if e := os.WriteFile(filepath.Join(opkg, "status"), []byte(status), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(opkg, "info/app.list"), []byte(filepath.Join(p, "config")+"\n"+p+"\n/etc/passwd\n"), 0600); e != nil {
		t.Fatal(e)
	}
	rows, e := s.Packages()
	if e != nil || len(rows) != 1 || rows[0].Name != "app" {
		t.Fatal(rows, e)
	}
	plan, e := s.PackagePaths("app")
	if e != nil || len(plan.Paths) != 1 || plan.Omitted != 2 {
		t.Fatal(plan, e)
	}
	if _, e = s.PackagePaths("../app"); e == nil {
		t.Fatal("invalid package")
	}
}
func TestUniversalStorageRefusesInsecureDirectory(t *testing.T) {
	s, p := fixture(t)
	if e := os.Mkdir(s.Dir, 0755); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Capture(context.Background(), []string{p}, nil); e == nil {
		t.Fatal("insecure store accepted")
	}
	if e := os.Remove(s.Dir); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(t.TempDir(), s.Dir); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Capture(context.Background(), []string{p}, nil); e == nil {
		t.Fatal("symlink store accepted")
	}
}

func TestGenericPackageSuggestionsAreExactAndNotAutomaticallyCaptured(t *testing.T) {
	s, _ := fixture(t)
	pkg := "arbitrary-new-app"
	root := filepath.Join(s.Root, "lib/opkg")
	if err := os.MkdirAll(filepath.Join(root, "info"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "status"), []byte("Package: "+pkg+"\nVersion: 1.0\nStatus: install ok installed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(s.Root, "etc", pkg)
	for _, p := range []string{cfg, filepath.Join(s.Root, "etc", pkg+"-other"), filepath.Join(s.Root, "var/lib")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(s.Root, "etc", pkg+"-other"), filepath.Join(s.Root, "var/lib", pkg)); err != nil {
		t.Fatal(err)
	}
	owned := filepath.Join(cfg, "owned.conf")
	if err := os.WriteFile(owned, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "info", pkg+".list"), []byte(owned+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PackagePaths(pkg)
	if err != nil || len(plan.Paths) != 1 || plan.Paths[0] != owned || len(plan.Suggested) != 1 || plan.Suggested[0] != cfg {
		t.Fatalf("unexpected plan %+v %v", plan, err)
	}
	for _, p := range s.Presets() {
		if p.ID != "entware" && p.ID != "routerforge" {
			t.Fatal("hardcoded third-party preset", p)
		}
	}
}

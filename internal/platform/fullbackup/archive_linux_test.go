//go:build linux

package fullbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func budget() Budget { return Budget{Bytes: 8 << 30, Entries: 100000, Metadata: 128 << 20} }
func root(t *testing.T) (string, *os.File) {
	t.Helper()
	p := t.TempDir()
	f, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	return p, f
}
func put(t *testing.T, p string, b []byte) {
	t.Helper()
	if e := os.WriteFile(p, b, 0640); e != nil {
		t.Fatal(e)
	}
}
func round(t *testing.T, f *os.File, o Options) (Result, []byte) {
	t.Helper()
	var b bytes.Buffer
	r, e := Capture(context.Background(), f, &b, o)
	if e != nil {
		t.Fatal(e)
	}
	v, e := Verify(context.Background(), bytes.NewReader(b.Bytes()), o.Budget, nil)
	if e != nil || r != v {
		t.Fatalf("verify mismatch: %+v %+v %v", r, v, e)
	}
	return r, b.Bytes()
}
func TestMetadataAndOmissions(t *testing.T) {
	p, f := root(t)
	put(t, filepath.Join(p, "data"), []byte("abc"))
	if e := os.Link(filepath.Join(p, "data"), filepath.Join(p, "hard")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("/etc/hosts", filepath.Join(p, "link")); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(p, "empty"), 0750); e != nil {
		t.Fatal(e)
	}
	if e := syscall.Mkfifo(filepath.Join(p, "fifo"), 0600); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(p, "excluded"), []byte("private excluded"))
	sock, e := net.Listen("unix", filepath.Join(p, "socket"))
	if e != nil {
		t.Fatal(e)
	}
	defer sock.Close()
	if err := os.Mkdir(filepath.Join(p, "var"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p, "var", "run"), 0755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(p, "var", "run", "routerforge.pid"), []byte("1234\n"))
	attr := []byte{0, 255, 42}
	e = syscall.Setxattr(filepath.Join(p, "data"), "user.test", attr, 0)
	if e != nil {
		t.Fatal(e)
	}
	r, raw := round(t, f, Options{Budget: budget(), Exclude: []string{"opt/excluded"}, Native: []byte("native-config")})
	if r.Entries != 12 || r.Hardlinks != 1 || r.Symlinks != 1 || r.Omitted != 3 || r.Xattrs != 2 || !r.Native || r.Bytes != 16 {
		t.Fatalf("%+v", r)
	}
	gz, _ := gzip.NewReader(bytes.NewReader(raw))
	defer gz.Close()
	tr := tar.NewReader(gz)
	found := 0
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
		if h.Name == "opt/data" || h.Name == "opt/hard" {
			if h.Mode != 0640 || h.PAXRecords["RF.x."+base64.RawURLEncoding.EncodeToString([]byte("user.test"))] != base64.RawStdEncoding.EncodeToString(attr) {
				t.Fatal(h)
			}
			found++
		}
		if h.Name == "opt/link" && h.Linkname != "/etc/hosts" {
			t.Fatal("wrong link")
		}
		if h.Name == "opt/var/run/routerforge.pid" && h.PAXRecords["RF.omit"] != "runtime-pid" {
			t.Fatal("pid file was not omitted as runtime state")
		}
	}
	if found != 2 {
		t.Fatal(found)
	}
}
func TestLargeTree(t *testing.T) {
	p, f := root(t)
	for i := 0; i < 8300; i++ {
		put(t, filepath.Join(p, fmt.Sprintf("file-%05d", i)), nil)
	}
	r, _ := round(t, f, Options{Budget: budget()})
	if r.Entries != 8301 {
		t.Fatal(r)
	}
}
func TestBudgetsAndCancellation(t *testing.T) {
	p, f := root(t)
	put(t, filepath.Join(p, "a"), []byte("abc"))
	for _, b := range []Budget{{1, 100, 1 << 20}, {100, 1, 1 << 20}, {100, 100, 1024}} {
		var out bytes.Buffer
		if _, e := Capture(context.Background(), f, &out, Options{Budget: b}); !errors.Is(e, ErrBudget) {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if _, e := Capture(ctx, f, &out, Options{Budget: budget()}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
func TestChangedTree(t *testing.T) {
	p, f := root(t)
	put(t, filepath.Join(p, "a"), []byte("abc"))
	var out bytes.Buffer
	_, e := Capture(context.Background(), f, &out, Options{Budget: budget(), Progress: func(n int, b int64) {
		if n == 2 {
			put(t, filepath.Join(p, "new"), nil)
		}
	}})
	if e == nil {
		t.Fatal("changed directory accepted")
	}
	if !errors.Is(e, ErrInvalid) || !strings.Contains(e.Error(), "object changed during capture") || !strings.Contains(e.Error(), `path="opt"`) {
		t.Fatalf("missing directory-change diagnostics: %v", e)
	}
}
func TestExternalHardlinkFails(t *testing.T) {
	p, f := root(t)
	outside := filepath.Join(t.TempDir(), "a")
	put(t, outside, []byte("x"))
	if e := os.Link(outside, filepath.Join(p, "hard")); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	_, e := Capture(context.Background(), f, &out, Options{Budget: budget()})
	if !errors.Is(e, ErrInvalid) || !strings.Contains(e.Error(), "hardlink scope") || !strings.Contains(e.Error(), `path="opt/hard"`) || !strings.Contains(e.Error(), "nlink=2") {
		t.Fatalf("missing hardlink diagnostics: %v", e)
	}
}
func TestCorruptionAndTrailing(t *testing.T) {
	p, f := root(t)
	put(t, filepath.Join(p, "a"), []byte("abc"))
	_, raw := round(t, f, Options{Budget: budget()})
	for _, v := range [][]byte{raw[:len(raw)-1], append(append([]byte{}, raw...), 1), append(append([]byte{}, raw...), raw...)} {
		if _, e := Verify(context.Background(), bytes.NewReader(v), budget(), nil); e == nil {
			t.Fatal("invalid stream accepted")
		}
	}
}
func malicious(t *testing.T, headers []*tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	if e := record(tw, marker, []byte(consistency)); e != nil {
		t.Fatal(e)
	}
	for _, h := range headers {
		if e := tw.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
	}
	r := Result{Entries: len(headers), Consistency: consistency}
	b, _ := json.Marshal(r)
	if e := record(tw, footer, b); e != nil {
		t.Fatal(e)
	}
	tw.Close()
	gz.Close()
	return out.Bytes()
}
func TestUnsafeHeaders(t *testing.T) {
	dir := &tar.Header{Name: "opt", Mode: 0755, Typeflag: tar.TypeDir}
	for _, h := range []*tar.Header{{Name: "opt/../bad", Typeflag: tar.TypeReg}, {Name: "opt", Typeflag: tar.TypeDir}, {Name: "opt/missing/child", Typeflag: tar.TypeReg}, {Name: "opt/h", Typeflag: tar.TypeLink, Linkname: "opt/absent"}, {Name: "opt/d", Typeflag: tar.TypeChar}, {Name: "opt/a", Typeflag: tar.TypeReg, PAXRecords: map[string]string{"RF.x.bad!": "x"}}} {
		raw := malicious(t, []*tar.Header{dir, h})
		if _, e := Verify(context.Background(), bytes.NewReader(raw), budget(), nil); e == nil {
			t.Fatalf("accepted %+v", h)
		}
	}
}
func TestSymlinkParent(t *testing.T) {
	raw := malicious(t, []*tar.Header{{Name: "opt", Typeflag: tar.TypeDir}, {Name: "opt/l", Typeflag: tar.TypeSymlink, Linkname: "/tmp"}, {Name: "opt/l/child", Typeflag: tar.TypeReg}})
	if _, e := Verify(context.Background(), bytes.NewReader(raw), budget(), nil); e == nil {
		t.Fatal("symlink traversal accepted")
	}
}
func TestLargeLogicalFile(t *testing.T) {
	if testing.Short() {
		t.Skip("2 GiB streaming fixture")
	}
	p, f := root(t)
	q := filepath.Join(p, "large")
	d, e := os.Create(q)
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Truncate((2 << 30) + 1); e != nil {
		t.Fatal(e)
	}
	d.Close()
	r, raw := round(t, f, Options{Budget: budget()})
	if r.Bytes != (2<<30)+1 || len(raw) > 32<<20 {
		t.Fatal(r, len(raw))
	}
}

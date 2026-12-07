//go:build linux

package universalbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const offlineTestKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func offlineFixture(t *testing.T) (string, []byte, OfflineResult) {
	t.Helper()
	source := t.TempDir()
	d := filepath.Join(source, "bin")
	if e := os.Mkdir(d, 0750); e != nil {
		t.Fatal(e)
	}
	f := filepath.Join(d, "app")
	if e := os.WriteFile(f, []byte("sample app"), 0751); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(f, filepath.Join(d, "app-hard")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("app", filepath.Join(d, "app-soft")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("/opt/bin/app", filepath.Join(source, "absolute")); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(d, os.ModeSticky|0750); e != nil {
		t.Fatal(e)
	}
	when := time.Unix(1600000000, 123456789)
	if e := os.Chtimes(f, when, when); e != nil {
		t.Fatal(e)
	}
	if os.Geteuid() == 0 {
		if e := os.Chown(f, 123, 456); e != nil {
			t.Fatal(e)
		}
	}
	root, e := openRoot(source)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	var b bytes.Buffer
	r, e := captureOffline(context.Background(), root, &b, offlineTestKey, nil)
	if e != nil {
		t.Fatal(e)
	}
	return source, b.Bytes(), r
}
func TestOfflineRoundTrip(t *testing.T) {
	source, raw, c := offlineFixture(t)
	if c.Entries != 6 || c.Symlinks != 2 || c.Hardlinks != 1 || c.Bytes != 10 {
		t.Fatalf("capture %+v", c)
	}
	v, e := scanOffline(context.Background(), bytes.NewReader(raw), offlineTestKey, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(raw)
	if v.SHA256 != hex.EncodeToString(h[:]) || v.Entries != c.Entries || v.Bytes != c.Bytes {
		t.Fatalf("verify %+v", v)
	}

	stage := t.TempDir()
	r, e := extractOffline(context.Background(), bytes.NewReader(raw), offlineTestKey, stage, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r != v {
		t.Fatalf("mismatch %+v %+v", r, v)
	}
	original := filepath.Join(source, "bin/app")
	dest := filepath.Join(stage, "opt/bin/app")
	a, e := os.Stat(original)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.Stat(dest)
	if e != nil {
		t.Fatal(e)
	}
	if a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime()) || a.Sys().(*syscall.Stat_t).Uid != b.Sys().(*syscall.Stat_t).Uid || a.Sys().(*syscall.Stat_t).Gid != b.Sys().(*syscall.Stat_t).Gid {
		t.Fatal("regular metadata mismatch")
	}
	data, e := os.ReadFile(dest)
	if e != nil || string(data) != "sample app" {
		t.Fatal("data mismatch", e)
	}
	hard, e := os.Stat(filepath.Join(stage, "opt/bin/app-hard"))
	if e != nil || !os.SameFile(b, hard) {
		t.Fatal("hardlink mismatch", e)
	}
	for p, want := range map[string]string{"opt/bin/app-soft": "app", "opt/absolute": "/opt/bin/app"} {
		got, e := os.Readlink(filepath.Join(stage, p))
		if e != nil || got != want {
			t.Fatalf("symlink mismatch %s %v", got, e)
		}
	}
	d, e := os.Stat(filepath.Join(stage, "opt/bin"))
	if e != nil || d.Mode()&os.ModeSticky == 0 || d.Mode().Perm() != 0750 {
		t.Fatal("directory metadata mismatch", e)
	}
	if _, e = extractOffline(context.Background(), bytes.NewReader(raw), offlineTestKey, stage, nil); e == nil {
		t.Fatal("existing output overwritten")
	}
}
func TestOfflineIntegrityAndFormatSeparation(t *testing.T) {
	_, raw, _ := offlineFixture(t)
	for name, input := range map[string][]byte{"truncated": raw[:len(raw)-1], "trailing": append(append([]byte(nil), raw...), 1), "modified": append([]byte(nil), raw...)} {
		if name == "modified" {
			input[len(input)/2] ^= 1
		}
		if _, e := scanOffline(context.Background(), bytes.NewReader(input), offlineTestKey, nil, nil); e == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	if _, e := scanOffline(context.Background(), bytes.NewReader(raw), strings.Repeat("a", 64), nil, nil); e == nil {
		t.Fatal("wrong key accepted")
	}
	enc, e := newEnvelopeReader(bytes.NewReader(raw), offlineTestKey)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Verify(context.Background(), enc); e == nil {
		t.Fatal("ordinary archive parser accepted RFOM")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = scanOffline(ctx, bytes.NewReader(raw), offlineTestKey, nil, nil); e == nil {
		t.Fatal("ignored cancellation")
	}
}
func makeOfflineTar(t *testing.T, headers []*tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	enc, e := newEnvelopeWriter(&b, offlineTestKey)
	if e != nil {
		t.Fatal(e)
	}
	gz := gzip.NewWriter(enc)
	tw := tar.NewWriter(gz)
	if e = tw.WriteHeader(&tar.Header{Name: offlineMarker, Mode: 0600, Typeflag: tar.TypeReg, Size: int64(len(offlineMarkerData))}); e != nil {
		t.Fatal(e)
	}
	if _, e = io.WriteString(tw, offlineMarkerData); e != nil {
		t.Fatal(e)
	}
	for _, h := range headers {
		if e = tw.WriteHeader(h); e != nil {
			t.Fatal(e)
		}
		if h.Size > 0 {
			if _, e = tw.Write(make([]byte, h.Size)); e != nil {
				t.Fatal(e)
			}
		}
	}
	if e = tw.Close(); e != nil {
		t.Fatal(e)
	}
	if e = gz.Close(); e != nil {
		t.Fatal(e)
	}
	if e = enc.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestOfflineRejectHostileHeaders(t *testing.T) {
	root := func() *tar.Header { return &tar.Header{Name: "opt", Mode: 0755, Typeflag: tar.TypeDir} }
	reg := func(n string) *tar.Header { return &tar.Header{Name: n, Mode: 0600, Typeflag: tar.TypeReg} }
	sy := func(n, l string) *tar.Header {
		return &tar.Header{Name: n, Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: l}
	}
	cases := map[string][]*tar.Header{
		"traversal": {root(), reg("opt/../escape")}, "absolute": {root(), reg("/opt/escape")}, "duplicate": {root(), reg("opt/a"), reg("opt/a")}, "symlink parent": {root(), sy("opt/a", "b"), reg("opt/a/file")}, "external symlink": {root(), sy("opt/a", "/etc/passwd")}, "relative escape": {root(), sy("opt/a", "../etc")}, "hardlink forward": {root(), {Name: "opt/a", Mode: 0600, Typeflag: tar.TypeLink, Linkname: "opt/b"}, reg("opt/b")}, "hardlink to symlink": {root(), sy("opt/a", "b"), {Name: "opt/b", Mode: 0777, Typeflag: tar.TypeLink, Linkname: "opt/a"}}, "missing parent": {root(), reg("opt/a/b")}, "fifo": {root(), {Name: "opt/f", Mode: 0600, Typeflag: tar.TypeFifo}}, "setuid": {root(), {Name: "opt/f", Mode: 04755, Typeflag: tar.TypeReg}}, "xattr": {root(), {Name: "opt/f", Mode: 0600, Typeflag: tar.TypeReg, Xattrs: map[string]string{"user.test": "value"}}}}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			raw := makeOfflineTar(t, headers)
			if _, e := scanOffline(context.Background(), bytes.NewReader(raw), offlineTestKey, nil, nil); e == nil {
				t.Fatal("accepted unsafe archive")
			}
		})
	}
}
func TestOfflineCaptureRejectUnsupported(t *testing.T) {
	for _, kind := range []string{"external-link", "fifo", "setuid", "xattr", "external-hardlink"} {
		t.Run(kind, func(t *testing.T) {
			parent := t.TempDir()
			src := filepath.Join(parent, "source")
			if e := os.Mkdir(src, 0700); e != nil {
				t.Fatal(e)
			}
			p := filepath.Join(src, "f")
			switch kind {
			case "external-link":
				if e := os.Symlink("/etc/passwd", p); e != nil {
					t.Fatal(e)
				}
			case "fifo":
				if e := syscall.Mkfifo(p, 0600); e != nil {
					t.Fatal(e)
				}
			default:
				if e := os.WriteFile(p, []byte("x"), 0600); e != nil {
					t.Fatal(e)
				}
				switch kind {
				case "setuid":
					if e := os.Chmod(p, os.ModeSetuid|0700); e != nil {
						t.Fatal(e)
					}
				case "xattr":
					if e := syscall.Setxattr(p, "user.routerforge_test", []byte("v"), 0); e != nil {
						t.Skipf("xattr unavailable: %v", e)
					}
				case "external-hardlink":
					if e := os.Link(p, filepath.Join(parent, "outside")); e != nil {
						t.Fatal(e)
					}
				}
			}
			root, e := openRoot(src)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			if _, e = captureOffline(context.Background(), root, io.Discard, offlineTestKey, nil); e == nil {
				t.Fatal("accepted unsupported source")
			}
		})
	}
}
func TestOfflineMountPolicy(t *testing.T) {
	good := offlineMount{"42", "8:1", "/", "/mnt/old", "ro", "ext4", "ro"}
	if e := checkOfflineMount([]offlineMount{good}, "42", "/mnt/old", true); e != nil {
		t.Fatal(e)
	}
	rw := good
	rw.flags = "rw"
	rw.super = "rw"
	if e := checkOfflineMount([]offlineMount{rw}, "42", "/mnt/old", false); e != nil {
		t.Fatal(e)
	}
	bad := []offlineMount{good}
	bad[0].super = "rw"
	if checkOfflineMount(bad, "42", "/mnt/old", true) == nil {
		t.Fatal("writable superblock")
	}
	alias := good
	alias.id = "43"
	alias.point = "/opt"
	if checkOfflineMount([]offlineMount{good, alias}, "42", "/mnt/old", true) == nil {
		t.Fatal("active alias")
	}
	nested := alias
	nested.device = "8:2"
	nested.point = "/mnt/old/mount"
	if checkOfflineMount([]offlineMount{good, nested}, "42", "/mnt/old", true) == nil {
		t.Fatal("nested mount")
	}
	for _, p := range []string{"/", "/opt", "/opt/data", "/mnt"} {
		if checkOfflineMount([]offlineMount{good}, "42", p, true) == nil {
			t.Fatalf("accepted %s", p)
		}
	}
	if f, e := openOfflineVolume(t.TempDir(), false); e == nil {
		f.Close()
		t.Fatal("ordinary directory admitted")
	}
}

func TestOfflineStagingPublication(t *testing.T) {
	_, raw, _ := offlineFixture(t)
	target := t.TempDir()
	d, e := os.Open(target)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	ctx := context.Background()
	sentinel := filepath.Join(target, "existing")
	if e = os.WriteFile(sentinel, []byte("untouched"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []struct {
		raw      []byte
		key, sha string
	}{{raw, offlineTestKey, strings.Repeat("0", 64)}, {raw[:len(raw)-1], offlineTestKey, digest}, {raw, strings.Repeat("a", 64), digest}} {
		if _, e = restoreOfflineToVolume(ctx, bytes.NewReader(bad.raw), d, target, bad.key, bad.sha, nil); e == nil {
			t.Fatal("published failed restoration")
		}
		entries, e := os.ReadDir(target)
		if e != nil || len(entries) != 1 || entries[0].Name() != "existing" {
			t.Fatalf("unexpected output %v %v", entries, e)
		}
	}
	r, e := restoreOfflineToVolume(ctx, bytes.NewReader(raw), d, target, offlineTestKey, digest, nil)
	if e != nil {
		t.Fatal(e)
	}
	receipt, e := os.ReadFile(filepath.Join(filepath.Dir(r.Path), "READY"))
	if e != nil || string(receipt) != digest+"\n" {
		t.Fatal("missing receipt", e)
	}
	st, e := os.Stat(filepath.Dir(r.Path))
	if e != nil || st.Mode().Perm() != 0700 {
		t.Fatal("wrapper not private", e)
	}
	b, e := os.ReadFile(sentinel)
	if e != nil || string(b) != "untouched" {
		t.Fatal("existing data changed", e)
	}
}

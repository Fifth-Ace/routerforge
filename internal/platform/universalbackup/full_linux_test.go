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

func TestFullEncryptedRoundtrip(t *testing.T) {
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "file"), []byte("backup secret"), 0600); e != nil {
		t.Fatal(e)
	}
	d, e := os.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	key := strings.Repeat("ab", 32)
	b := fb.Budget{Bytes: 4 << 30, Entries: 100000, Metadata: 128 << 20}
	var dst bytes.Buffer
	r, e := captureFullRoot(context.Background(), d, &dst, key, fb.Options{Budget: b}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(dst.Bytes(), []byte("backup secret")) {
		t.Fatal("plaintext in stream")
	}
	v, e := FullVerify(context.Background(), bytes.NewReader(dst.Bytes()), key, b, nil)
	if e != nil || v != r {
		t.Fatal(r, v, e)
	}
	if _, e = FullVerify(context.Background(), bytes.NewReader(dst.Bytes()), strings.Repeat("cd", 32), b, nil); e == nil {
		t.Fatal("wrong key accepted")
	}
	raw := append([]byte(nil), dst.Bytes()...)
	raw[len(raw)-1] ^= 1
	if _, e = FullVerify(context.Background(), bytes.NewReader(raw), key, b, nil); e == nil {
		t.Fatal("corruption accepted")
	}
	if _, e = FullVerify(context.Background(), bytes.NewReader(dst.Bytes()[:dst.Len()-1]), key, b, nil); e == nil {
		t.Fatal("truncation accepted")
	}
	if _, e = scanOffline(context.Background(), bytes.NewReader(dst.Bytes()), key, nil, nil); e == nil {
		t.Fatal("full archive accepted as RFOM")
	}
}
func TestFullEnvelopeLimitsIndependent(t *testing.T) {
	key := strings.Repeat("ef", 32)
	var dst bytes.Buffer
	w, e := newEnvelopeWriter(&dst, key)
	if e != nil {
		t.Fatal(e)
	}
	if w.limit != MaxArchiveBytes {
		t.Fatal("legacy writer limit")
	}
	r, e := newEnvelopeReader(bytes.NewReader(dst.Bytes()), key)
	if e != nil || r.limit != MaxArchiveBytes {
		t.Fatal("legacy reader limit", e)
	}
	w.total = MaxArchiveBytes
	if e = w.record([]byte{1}); e == nil {
		t.Fatal("legacy limit bypassed")
	}
	w.total = MaxArchiveBytes
	w.limit = MaxArchiveBytes + 10
	if e = w.record([]byte{1}); e != nil {
		t.Fatal("opt-in limit failed", e)
	}
}

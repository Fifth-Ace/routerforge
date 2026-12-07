//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func encodeFixture(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w, e := newEnvelopeWriter(&b, testKey)
	if e != nil {
		t.Fatal(e)
	}
	for len(data) > 0 {
		n := 777
		if n > len(data) {
			n = len(data)
		}
		if k, e := w.Write(data[:n]); e != nil || k != n {
			t.Fatal(k, e)
		}
		data = data[n:]
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = w.Write([]byte("late")); !errors.Is(e, io.ErrClosedPipe) {
		t.Fatal(e)
	}
	return b.Bytes()
}
func decodeFixture(data []byte, key string) ([]byte, error) {
	r, e := newEnvelopeReader(bytes.NewReader(data), key)
	if e != nil {
		return nil, e
	}
	return io.ReadAll(r)
}
func TestUniversalEnvelopeRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, envelopeChunk - 1, envelopeChunk, envelopeChunk + 1, 3*envelopeChunk + 31, 2 << 20} {
		data := make([]byte, n)
		if _, e := rand.Read(data); e != nil {
			t.Fatal(e)
		}
		a := encodeFixture(t, data)
		b := encodeFixture(t, data)
		if bytes.Equal(a, b) {
			t.Fatal("salt reused")
		}
		decoded, e := decodeFixture(a, testKey)
		if e != nil || !bytes.Equal(decoded, data) {
			t.Fatal(n, e)
		}
	}
}
func TestUniversalEnvelopeRejectsDamage(t *testing.T) {
	data := make([]byte, 2*envelopeChunk+1)
	if _, e := rand.Read(data); e != nil {
		t.Fatal(e)
	}
	raw := encodeFixture(t, data)
	rec := envelopeChunk + 20
	tests := map[string][]byte{
		"empty": {}, "truncated_header": raw[:envelopeHeader-1], "truncated_body": raw[:envelopeHeader+100], "missing_terminal": raw[:len(raw)-20], "truncated_terminal": raw[:len(raw)-1],
		"trailing": append(bytes.Clone(raw), 0), "second_stream": append(bytes.Clone(raw), raw...),
		"reordered": append(append(append(bytes.Clone(raw[:envelopeHeader]), raw[envelopeHeader+rec:envelopeHeader+2*rec]...), raw[envelopeHeader:envelopeHeader+rec]...), raw[envelopeHeader+2*rec:]...),
		"duplicate": append(append(bytes.Clone(raw[:envelopeHeader+rec]), raw[envelopeHeader:envelopeHeader+rec]...), raw[envelopeHeader+rec:]...),
	}
	for name, offset := range map[string]int{"magic": 0, "salt": len(envelopeMagic), "length": envelopeHeader, "ciphertext": envelopeHeader + 4, "terminal_tag": len(raw) - 1} {
		x := bytes.Clone(raw)
		x[offset] ^= 0x80
		tests[name] = x
	}
	for name, b := range tests {
		t.Run(name, func(t *testing.T) {
			if _, e := decodeFixture(b, testKey); e == nil {
				t.Fatal("accepted corrupt archive")
			}
		})
	}
	for _, key := range []string{"", strings.Repeat("z", 64), strings.Repeat("a", 64)} {
		if _, e := decodeFixture(raw, key); e == nil {
			t.Fatal("accepted wrong key")
		}
	}
}
func TestUniversalEncryptedStore(t *testing.T) {
	s, p := fixture(t)
	ctx := context.Background()
	if _, e := s.CaptureEncrypted(ctx, []string{p}, "", nil); !errors.Is(e, ErrEncryption) {
		t.Fatal(e)
	}
	result, e := s.CaptureEncrypted(ctx, []string{s.Root}, testKey, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !Encrypted(result.Archive.Name) || result.Excluded != 1 {
		t.Fatal(result)
	}
	path := filepath.Join(s.Dir, result.Archive.Name)
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != result.SHA256 || !bytes.HasPrefix(raw, []byte(envelopeMagic)) {
		t.Fatal("ciphertext digest")
	}
	if _, e = s.Verify(ctx, result.Archive.Name); !errors.Is(e, ErrEncryption) {
		t.Fatal(e)
	}
	if _, e = s.VerifyKey(ctx, result.Archive.Name, strings.Repeat("f", 64)); !errors.Is(e, ErrEncryption) {
		t.Fatal(e)
	}
	if r, e := s.VerifyKey(ctx, result.Archive.Name, testKey); e != nil || r.SHA256 != result.SHA256 {
		t.Fatal(r, e)
	}
	plain, e := s.Capture(ctx, []string{p}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Verify(ctx, plain.Archive.Name); e != nil {
		t.Fatal(e)
	}
	rows, e := s.List()
	if e != nil || len(rows) != 2 {
		t.Fatal(rows, e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = s.CaptureEncrypted(cancelled, []string{p}, testKey, nil); e == nil {
		t.Fatal("cancelled capture accepted")
	}
	entries, e := os.ReadDir(s.Dir)
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".capture-") {
			t.Fatal("leftover temporary archive")
		}
	}
	raw[len(raw)-1] ^= 1
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.VerifyKey(ctx, result.Archive.Name, testKey); !errors.Is(e, ErrEncryption) {
		t.Fatal(e)
	}
	if e = s.Delete(result.Archive.Name); e != nil {
		t.Fatal(e)
	}
	rows, e = s.List()
	if e != nil || len(rows) != 1 || rows[0].Name != plain.Archive.Name {
		t.Fatal(rows, e)
	}
}

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }
func TestUniversalEnvelopeShortWrite(t *testing.T) {
	if _, e := newEnvelopeWriter(shortWriter{}, testKey); !errors.Is(e, io.ErrShortWrite) {
		t.Fatal(e)
	}
}

// Independently generated using Python cryptography HKDF and AESGCM.
func TestUniversalEnvelopeInteropVector(t *testing.T) {
	raw, e := hex.DecodeString("524655422d454e432d310a000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f0000001ca5446b3aeaa0a33a31ca381d67322410a8b8d3a6dc3c6a4ad797a8377421f3f0458e0700883f52bc9b97bd5f00000000d028ecec54385bb75740768e9a76a922")
	if e != nil {
		t.Fatal(e)
	}
	decoded, e := decodeFixture(raw, testKey)
	if e != nil || string(decoded) != "RouterForge UBR test vector\n" {
		t.Fatal(e)
	}
}

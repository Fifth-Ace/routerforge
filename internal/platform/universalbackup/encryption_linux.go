//go:build linux

package universalbackup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
)

// RFUB v1 is a streaming envelope, not the small Config Vault RFVAULT format.
// A random per-archive salt derives a fresh AES-256 key using HKDF-SHA256.
// Each record authenticates the header, sequence number and plaintext length.
// An authenticated empty terminal record and physical EOF are mandatory.
const envelopeMagic = "RFUB-ENC-1\n"
const envelopeChunk = 64 << 10
const envelopeHeader = len(envelopeMagic) + 32
const MaxArchiveBytes int64 = MaxBytes + (64 << 20)

var ErrEncryption = errors.New("BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE")

func ValidKey(key string) bool {
	if len(key) != 64 {
		return false
	}
	var raw [32]byte
	_, e := hex.Decode(raw[:], []byte(key))
	clear(raw[:])
	return e == nil
}

func envelopeAEAD(key string, header, binding []byte) (cipher.AEAD, error) {
	if !ValidKey(key) || len(header) != envelopeHeader || !bytes.Equal(header[:len(envelopeMagic)], []byte(envelopeMagic)) {
		return nil, ErrEncryption
	}
	var raw [32]byte
	if _, e := hex.Decode(raw[:], []byte(key)); e != nil {
		return nil, ErrEncryption
	}
	// HKDF extract (salt, IKM), followed by one 32-byte expand block.
	extract := hmac.New(sha256.New, header[len(envelopeMagic):])
	extract.Write(raw[:])
	clear(raw[:])
	prk := extract.Sum(nil)
	defer clear(prk)
	expand := hmac.New(sha256.New, prk)
	expand.Write([]byte("RouterForge UBR v1 AES-256-GCM\x01"))
	expand.Write(binding)
	derived := expand.Sum(nil)
	defer clear(derived)
	block, e := aes.NewCipher(derived)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(block)
}

type recordProtection interface {
	Overhead() int
	Seal(dst, nonce, plaintext, additionalData []byte) []byte
	Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error)
}

func envelopeProtection(key string, header, binding []byte, encrypted bool) (recordProtection, error) {
	if encrypted {
		return envelopeAEAD(key, header, binding)
	}
	if key != "" || !bytes.HasPrefix(header, []byte(envelopeMagic)) {
		return nil, ErrEncryption
	}
	return checksumRecords{binding: binding}, nil
}

// checksumRecords detects corruption of unencrypted archives. Since the digest
// has no secret key, it provides no authentication against deliberate rewriting.
type checksumRecords struct {
	binding []byte
}

func (c checksumRecords) Overhead() int { return sha256.Size }

func (c checksumRecords) digest(ad, p []byte) []byte {
	h := sha256.New()
	h.Write(c.binding)
	h.Write(ad)
	h.Write(p)
	return h.Sum(nil)
}

func (c checksumRecords) Seal(dst, _, p, ad []byte) []byte {
	return append(append(dst, p...), c.digest(ad, p)...)
}

func (c checksumRecords) Open(dst, _, sealed, ad []byte) ([]byte, error) {
	n := len(sealed) - c.Overhead()
	if n < 0 || !bytes.Equal(sealed[n:], c.digest(ad, sealed[:n])) {
		return nil, ErrRFFIntegrity
	}
	return append(dst, sealed[:n]...), nil
}

func recordParams(header []byte, seq uint64, size uint32) ([12]byte, [envelopeHeader + 12]byte) {
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:], seq)
	var aad [envelopeHeader + 12]byte
	copy(aad[:], header)
	binary.BigEndian.PutUint64(aad[envelopeHeader:], seq)
	binary.BigEndian.PutUint32(aad[envelopeHeader+8:], size)
	return nonce, aad
}
func writeFull(w io.Writer, b []byte) error {
	n, e := w.Write(b)
	if e == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return e
}

type envelopeWriter struct {
	dst    io.Writer
	aead   recordProtection
	header [envelopeHeader]byte
	buf    []byte
	sealed []byte
	seq    uint64
	total  int64
	limit  int64
	closed bool
	err    error
}

func newEnvelopeWriter(dst io.Writer, key string) (*envelopeWriter, error) {
	return newBoundEnvelopeWriter(dst, key, nil, true)
}

func newBoundEnvelopeWriter(dst io.Writer, key string, binding []byte, encrypted bool) (*envelopeWriter, error) {
	w := &envelopeWriter{limit: MaxArchiveBytes, dst: dst, buf: make([]byte, 0, envelopeChunk), sealed: make([]byte, 0, envelopeChunk+sha256.Size)}
	copy(w.header[:], envelopeMagic)
	if _, e := rand.Read(w.header[len(envelopeMagic):]); e != nil {
		return nil, e
	}
	var e error
	w.aead, e = envelopeProtection(key, w.header[:], binding, encrypted)
	if e != nil {
		return nil, e
	}
	if e = writeFull(dst, w.header[:]); e != nil {
		return nil, e
	}
	return w, nil
}
func (w *envelopeWriter) record(p []byte) error {
	if w.seq >= uint64(w.limit/envelopeChunk)+2 || int64(len(p)) > w.limit-w.total {
		return ErrLimit
	}
	nonce, aad := recordParams(w.header[:], w.seq, uint32(len(p)))
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(p)))
	w.sealed = w.aead.Seal(w.sealed[:0], nonce[:], p, aad[:])
	if e := writeFull(w.dst, size[:]); e != nil {
		return e
	}
	if e := writeFull(w.dst, w.sealed); e != nil {
		return e
	}
	w.seq++
	w.total += int64(len(p))
	return nil
}
func (w *envelopeWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	if w.err != nil {
		return 0, w.err
	}
	n := 0
	for len(p) > 0 {
		k := envelopeChunk - len(w.buf)
		if k > len(p) {
			k = len(p)
		}
		w.buf = append(w.buf, p[:k]...)
		p = p[k:]
		n += k
		if len(w.buf) == envelopeChunk {
			w.err = w.record(w.buf)
			if w.err != nil {
				return n, w.err
			}
			clear(w.buf)
			w.buf = w.buf[:0]
		}
	}
	return n, nil
}
func (w *envelopeWriter) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true
	defer clear(w.buf)
	if w.err != nil {
		return w.err
	}
	if len(w.buf) > 0 {
		w.err = w.record(w.buf)
		if w.err != nil {
			return w.err
		}
	}
	w.err = w.record(nil)
	return w.err
}

type envelopeReader struct {
	src       io.Reader
	aead      recordProtection
	header    [envelopeHeader]byte
	cipherbuf []byte
	plain     []byte
	seq       uint64
	total     int64
	limit     int64
	short     bool
	done      bool
	err       error
}

func newEnvelopeReader(src io.Reader, key string) (*envelopeReader, error) {
	return newBoundEnvelopeReader(src, key, nil, true)
}

func newBoundEnvelopeReader(src io.Reader, key string, binding []byte, encrypted bool) (*envelopeReader, error) {
	r := &envelopeReader{limit: MaxArchiveBytes, src: src, cipherbuf: make([]byte, envelopeChunk+sha256.Size)}
	if _, e := io.ReadFull(src, r.header[:]); e != nil {
		return nil, ErrEncryption
	}
	var e error
	r.aead, e = envelopeProtection(key, r.header[:], binding, encrypted)
	if e != nil {
		return nil, e
	}
	return r, nil
}
func (r *envelopeReader) next() error {
	var size [4]byte
	if _, e := io.ReadFull(r.src, size[:]); e != nil {
		return ErrEncryption
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > envelopeChunk || (r.short && n != 0) || r.seq >= uint64(r.limit/envelopeChunk)+2 || int64(n) > r.limit-r.total {
		return ErrEncryption
	}
	b := r.cipherbuf[:int(n)+r.aead.Overhead()]
	if _, e := io.ReadFull(r.src, b); e != nil {
		return ErrEncryption
	}
	nonce, aad := recordParams(r.header[:], r.seq, n)
	p, e := r.aead.Open(b[:0], nonce[:], b, aad[:])
	if e != nil {
		if errors.Is(e, ErrRFFIntegrity) {
			return e
		}
		return ErrEncryption
	}
	r.seq++
	r.total += int64(n)
	if n == 0 {
		var extra [1]byte
		if k, e := io.ReadFull(r.src, extra[:]); k != 0 || e != io.EOF {
			return ErrEncryption
		}
		r.done = true
		return io.EOF
	}
	r.short = n < envelopeChunk
	r.plain = p
	return nil
}
func (r *envelopeReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.err != nil {
		return 0, r.err
	}
	if r.done {
		return 0, io.EOF
	}
	if len(r.plain) == 0 {
		if e := r.next(); e != nil {
			r.err = e
			return 0, e
		}
	}
	n := copy(p, r.plain)
	clear(r.plain[:n])
	r.plain = r.plain[n:]
	return n, nil
}

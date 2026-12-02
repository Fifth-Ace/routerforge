package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// The daemon is the only supported writer. Serialize key creation, migration,
// replacement and removal with polling and read-only credential projections.
var vaultMu sync.Mutex

const vaultKeyName = "vault-key-v1"
const vaultRecordLimit = 4096

type sealedCredential struct {
	Version    int     `json:"version"`
	Binding    binding `json:"binding"`
	Nonce      []byte  `json:"nonce"`
	Ciphertext []byte  `json:"ciphertext"`
}

func readPrivate(path string, limit int64) ([]byte, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !safeOwner(st, 0600, false) || st.Size() > limit {
		return nil, errCredential
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return nil, errCredential
	}
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, errCredential
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) || !safeOwner(opened, 0600, false) {
		return nil, errCredential
	}
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(raw)) > limit {
		return nil, errCredential
	}
	return raw, nil
}

func syncVaultDir(dir string) error {
	d, e := os.Open(dir)
	if e != nil {
		return errCredential
	}
	defer d.Close()
	if d.Sync() != nil {
		return errCredential
	}
	return nil
}

// The directory is private and the only supported writer is the daemon. A
// temporary file is fully synced before rename; no plaintext is written here.
func writePrivate(dir, path string, raw []byte) error {
	if st, e := os.Lstat(path); e == nil {
		stat, ok := st.Sys().(*syscall.Stat_t)
		if !safeOwner(st, 0600, false) || !ok || stat.Nlink != 1 {
			return errCredential
		}
	} else if !os.IsNotExist(e) {
		return errCredential
	}
	f, e := os.CreateTemp(dir, ".vault-")
	if e != nil {
		return errCredential
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(raw); e != nil {
		return errCredential
	}
	if f.Sync() != nil || f.Close() != nil || os.Rename(f.Name(), path) != nil {
		return errCredential
	}
	return syncVaultDir(dir)
}

func validLegacy(raw []byte, id string) (credential, bool) {
	var c credential
	if strictJSON(bytes.NewReader(raw), &c) != nil || c.Binding.ConnectionID != id || !rfsToken.MatchString(c.Token) || !rfsID.MatchString(c.Binding.DeviceID) || !rfsID.MatchString(c.Binding.EndpointID) || c.Binding.Host == "" || c.Binding.Port < 1 || c.Binding.Port > 65535 {
		return credential{}, false
	}
	return c, true
}

// Never recreate a lost key in the presence of ciphertext (or ambiguous
// records). A missing or malformed key must fail closed, not orphan secrets.
func (s credentialStore) vaultKey(create bool) ([]byte, error) {
	p := filepath.Join(s.dir, vaultKeyName)
	raw, e := readPrivate(p, 32)
	if e == nil {
		if len(raw) != 32 {
			return nil, errCredential
		}
		return raw, nil
	}
	if !create || !os.IsNotExist(e) {
		return nil, errCredential
	}
	entries, e := os.ReadDir(s.dir)
	if e != nil {
		return nil, errCredential
	}
	for _, entry := range entries {
		// SSH ciphertext shares this key. Never recreate it if any SSH record remains.
		if strings.HasPrefix(entry.Name(), "ssh-") && strings.HasSuffix(entry.Name(), ".json") {
			return nil, errCredential
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if id == entry.Name() || !rfsID.MatchString(id) {
			continue
		}
		raw, e := readPrivate(filepath.Join(s.dir, entry.Name()), vaultRecordLimit)
		if e != nil {
			return nil, errCredential
		}
		if _, ok := validLegacy(raw, id); !ok {
			return nil, errCredential
		}
	}
	raw = make([]byte, 32)
	if _, e = io.ReadFull(rand.Reader, raw); e != nil {
		return nil, errCredential
	}
	if writePrivate(s.dir, p, raw) != nil {
		return nil, errCredential
	}
	return raw, nil
}

func vaultCipher(key []byte) (cipher.AEAD, error) {
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, errCredential
	}
	return cipher.NewGCM(block)
}
func vaultAAD(b binding) []byte {
	raw, _ := json.Marshal(b)
	return append([]byte("routerforge:server-vault:v1:rfs-bearer\x00"), raw...)
}
func (s credentialStore) seal(b binding, token string, p string) error {
	key, e := s.vaultKey(true)
	if e != nil {
		return errCredential
	}
	aead, e := vaultCipher(key)
	if e != nil {
		return errCredential
	}
	nonce := make([]byte, aead.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		return errCredential
	}
	envelope := sealedCredential{1, b, nonce, aead.Seal(nil, nonce, []byte(token), vaultAAD(b))}
	raw, e := json.Marshal(envelope)
	if e != nil || len(raw) > vaultRecordLimit {
		return errCredential
	}
	return writePrivate(s.dir, p, raw)
}
func (s credentialStore) load(b binding) (string, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	p, e := s.path(b.ConnectionID)
	if e != nil || s.directory(false) != nil {
		return "", errCredential
	}
	raw, e := readPrivate(p, vaultRecordLimit)
	if e != nil {
		return "", errCredential
	}
	var c sealedCredential
	if strictJSON(bytes.NewReader(raw), &c) == nil && c.Version == 1 {
		if c.Binding != b {
			return "", errCredential
		}
		key, e := s.vaultKey(false)
		if e != nil {
			return "", errCredential
		}
		aead, e := vaultCipher(key)
		if e != nil || len(c.Nonce) != aead.NonceSize() || len(c.Ciphertext) != 43+aead.Overhead() {
			return "", errCredential
		}
		plain, e := aead.Open(nil, c.Nonce, c.Ciphertext, vaultAAD(b))
		if e != nil || !rfsToken.Match(plain) {
			return "", errCredential
		}
		return string(plain), nil
	}
	// Migrate only an exact, valid legacy binding. If encryption/persistence
	// fails, do not send the old token over the network. The original record
	// is retained until an atomic rename succeeds. No automatic re-binding.
	old, ok := validLegacy(raw, b.ConnectionID)
	if !ok || old.Binding != b || s.seal(b, old.Token, p) != nil {
		return "", errCredential
	}
	return old.Token, nil
}
func (s credentialStore) save(b binding, token string) error {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	p, e := s.path(b.ConnectionID)
	if e != nil || !rfsToken.MatchString(token) || s.directory(true) != nil {
		return errCredential
	}
	return s.seal(b, token, p)
}
func (s credentialStore) remove(id string) error {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	p, e := s.path(id)
	if e != nil {
		return errCredential
	}
	if _, e = os.Lstat(s.dir); os.IsNotExist(e) {
		return nil
	}
	if s.directory(false) != nil {
		return errCredential
	}
	st, e := os.Lstat(p)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || !safeOwner(st, 0600, false) {
		return errCredential
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return errCredential
	}
	if os.Remove(p) != nil {
		return errCredential
	}
	return syncVaultDir(s.dir)
}

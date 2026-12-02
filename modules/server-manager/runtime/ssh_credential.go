package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"golang.org/x/crypto/ssh"
)

// SSH records share the existing private vault key but have a distinct file
// namespace and AAD domain. They never enter the portable catalogue.
const sshCredentialBodyLimit = 64 << 10
const sshCredentialRecordLimit = 96 << 10

var sshUsername = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,127}$`)
var errSSHCredential = errors.New("SSH_CREDENTIAL_UNAVAILABLE")

type sshCredentialProfile struct {
	Username   string `json:"username"`
	Method     string `json:"method"`
	Password   string `json:"password"`
	PrivateKey string `json:"privateKey"`
	Passphrase string `json:"passphrase"`
}
type sshCredentialRecord struct {
	Version     int     `json:"version"`
	Binding     binding `json:"binding"`
	Fingerprint string  `json:"fingerprint"`
	Nonce       []byte  `json:"nonce"`
	Ciphertext  []byte  `json:"ciphertext"`
}
type sshCredentialRequest struct {
	ConnectionID string                `json:"connectionId"`
	ETag         string                `json:"etag"`
	Confirm      string                `json:"confirm"`
	Action       string                `json:"action"`
	Revision     string                `json:"revision"`
	Fingerprint  string                `json:"fingerprint"`
	Profile      *sshCredentialProfile `json:"profile"`
}
type sshCredentialResult struct {
	State       string `json:"state"`
	Method      string `json:"method,omitempty"`
	Revision    string `json:"revision,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Enabled     bool   `json:"enabled"`
}

func validSSHSecret(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func validSSHProfile(p sshCredentialProfile) bool {
	if !sshUsername.MatchString(p.Username) || !validSSHSecret(p.Password, 1024) || !validSSHSecret(p.Passphrase, 1024) || !validSSHSecret(p.PrivateKey, 24<<10) {
		return false
	}
	switch p.Method {
	case "password":
		return p.Password != "" && p.PrivateKey == "" && p.Passphrase == ""
	case "private-key":
		if p.Password != "" || p.PrivateKey == "" {
			return false
		}
		// Only envelope syntax is checked here. Parsing/decrypting private keys
		// and testing authentication belong to the future isolated session worker.
		raw := bytes.TrimSpace([]byte(p.PrivateKey))
		block, rest := pem.Decode(raw)
		if block == nil || len(block.Bytes) == 0 || len(bytes.TrimSpace(rest)) != 0 || !bytes.HasPrefix(raw, []byte("-----BEGIN "+block.Type+"-----")) {
			return false
		}
		switch block.Type {
		case "OPENSSH PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "PRIVATE KEY":
			return true
		}
	}
	return false
}
func sshCredentialAAD(b binding, fp string) []byte {
	raw, _ := json.Marshal(struct {
		Binding     binding `json:"binding"`
		Fingerprint string  `json:"fingerprint"`
	}{b, fp})
	return append([]byte("routerforge:server-vault:v1:ssh-profile\x00"), raw...)
}
func (s credentialStore) sshPath(id string) string { return filepath.Join(s.dir, "ssh-"+id+".json") }

// Caller holds vaultMu. A missing record is distinct from a broken vault.
func (s credentialStore) readSSH(id string) (rec sshCredentialRecord, p sshCredentialProfile, revision string, err error) {
	if !rfsID.MatchString(id) {
		return rec, p, "", errSSHCredential
	}
	if _, e := os.Lstat(s.dir); os.IsNotExist(e) {
		return rec, p, "", nil
	}
	if s.directory(false) != nil {
		return rec, p, "", errSSHCredential
	}
	raw, e := readPrivate(s.sshPath(id), sshCredentialRecordLimit)
	if os.IsNotExist(e) {
		return rec, p, "", nil
	}
	if e != nil || strictJSON(bytes.NewReader(raw), &rec) != nil || rec.Version != 1 || rec.Binding.ConnectionID != id || !validHostBinding(rec.Binding) || !fingerprintPattern.MatchString(rec.Fingerprint) {
		return rec, p, "", errSSHCredential
	}
	key, e := s.vaultKey(false)
	if e != nil {
		return rec, p, "", errSSHCredential
	}
	defer clear(key)
	aead, e := vaultCipher(key)
	if e != nil || len(rec.Nonce) != aead.NonceSize() || len(rec.Ciphertext) < aead.Overhead() {
		return rec, p, "", errSSHCredential
	}
	plain, e := aead.Open(nil, rec.Nonce, rec.Ciphertext, sshCredentialAAD(rec.Binding, rec.Fingerprint))
	if e != nil {
		return rec, p, "", errSSHCredential
	}
	defer clear(plain)
	if strictJSON(bytes.NewReader(plain), &p) != nil || !validSSHProfile(p) {
		return rec, sshCredentialProfile{}, "", errSSHCredential
	}
	sum := sha256.Sum256(raw)
	return rec, p, hex.EncodeToString(sum[:]), nil
}
func (s credentialStore) writeSSH(b binding, fp string, p sshCredentialProfile) error {
	if !validHostBinding(b) || !fingerprintPattern.MatchString(fp) || !validSSHProfile(p) || s.directory(true) != nil {
		return errSSHCredential
	}
	key, e := s.vaultKey(true)
	if e != nil {
		return errSSHCredential
	}
	defer clear(key)
	aead, e := vaultCipher(key)
	if e != nil {
		return errSSHCredential
	}
	plain, e := json.Marshal(p)
	if e != nil {
		return errSSHCredential
	}
	defer clear(plain)
	nonce := make([]byte, aead.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		return errSSHCredential
	}
	raw, e := json.Marshal(sshCredentialRecord{1, b, fp, nonce, aead.Seal(nil, nonce, plain, sshCredentialAAD(b, fp))})
	if e != nil || len(raw) > sshCredentialRecordLimit {
		return errSSHCredential
	}
	return writePrivate(s.dir, s.sshPath(b.ConnectionID), raw)
}

// Reject aliases accepted by encoding/json's case-insensitive field matching.
func exactSSHRequestKeys(v any) bool {
	obj, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for k, x := range obj {
		switch k {
		case "connectionId", "etag", "confirm", "action", "revision", "fingerprint":
		case "profile":
			if x == nil {
				continue
			}
			p, ok := x.(map[string]any)
			if !ok {
				return false
			}
			for field := range p {
				switch field {
				case "username", "method", "password", "privateKey", "passphrase":
				default:
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
func (s credentialStore) sshAction(h *hostTrust, store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { reply(w, r, code, map[string]string{"error": msg}) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "SSH_ROOT_SESSION_REQUIRED")
		return
	}
	var a sshCredentialRequest
	media, _, me := mime.ParseMediaType(r.Header.Get("Content-Type"))
	raw, re := io.ReadAll(http.MaxBytesReader(w, r.Body, sshCredentialBodyLimit))
	defer clear(raw)
	decoded, de := contract.Decode(raw)
	if me != nil || media != "application/json" || re != nil || de != nil || !exactSSHRequestKeys(decoded) || strictJSON(bytes.NewReader(raw), &a) != nil || !rfsID.MatchString(a.ConnectionID) || a.Confirm != a.ConnectionID || a.ETag == "" {
		fail(400, "SSH_CREDENTIAL_INVALID_REQUEST")
		return
	}
	if (a.Action == "status" && (a.Profile != nil || a.Revision != "" || a.Fingerprint != "")) || (a.Action == "remove" && (a.Profile != nil || a.Revision == "" || a.Fingerprint != "")) || (a.Action == "save" && (a.Profile == nil || !validSSHProfile(*a.Profile) || !fingerprintPattern.MatchString(a.Fingerprint))) || (a.Action != "status" && a.Action != "remove" && a.Action != "save") {
		fail(400, "SSH_CREDENTIAL_INVALID_REQUEST")
		return
	}
	if !h.mu.TryLock() {
		fail(429, "SSH_TRUST_BUSY")
		return
	}
	defer h.mu.Unlock()
	if !vaultMu.TryLock() {
		fail(429, "SSH_CREDENTIAL_BUSY")
		return
	}
	defer vaultMu.Unlock()
	state, e := store.Get()
	if e != nil || state.Current.ETag != a.ETag {
		fail(409, "SSH_CATALOG_CHANGED")
		return
	}
	b, enabled, ok := sshConnectionBinding(state, a.ConnectionID)
	rec, p, rev, e := s.readSSH(a.ConnectionID)
	if e != nil {
		fail(503, "SSH_CREDENTIAL_UNAVAILABLE")
		return
	}
	if !ok && rev == "" {
		fail(400, "SSH_CONNECTION_REQUIRED")
		return
	}
	// Removal is allowed for orphaned records, even after trust is revoked.
	if a.Action == "remove" {
		if rev == "" || a.Revision != rev || r.Context().Err() != nil {
			fail(409, "SSH_CREDENTIAL_CHANGED")
			return
		}
		if os.Remove(s.sshPath(a.ConnectionID)) != nil || syncVaultDir(s.dir) != nil {
			fail(503, "SSH_CREDENTIAL_UNAVAILABLE")
			return
		}
		reply(w, r, 200, sshCredentialResult{State: "removed"})
		return
	}
	tr, key, e := h.load(a.ConnectionID)
	if e != nil {
		fail(503, "SSH_TRUST_STORE_UNAVAILABLE")
		return
	}
	fp := ""
	if ok && key != nil && tr.Binding == b {
		fp = ssh.FingerprintSHA256(key)
	}
	out := sshCredentialResult{State: "trust-required", Enabled: ok && enabled, Fingerprint: fp, Revision: rev}
	if fp != "" {
		out.State = "empty"
	}
	if rev != "" {
		out.Method = p.Method
		out.State = "binding-changed"
		if ok && fp != "" && rec.Binding == b && rec.Fingerprint == fp {
			out.State = "stored"
		}
	}
	if a.Action == "status" {
		reply(w, r, 200, out)
		return
	}
	if !out.Enabled || fp == "" || a.Fingerprint != fp || a.Revision != rev || out.State == "binding-changed" || r.Context().Err() != nil {
		fail(409, "SSH_CREDENTIAL_BINDING_CHANGED")
		return
	}
	current, e := store.Get()
	if e != nil || current.Current.ETag != a.ETag {
		fail(409, "SSH_CATALOG_CHANGED")
		return
	}
	if s.writeSSH(b, fp, *a.Profile) != nil {
		fail(503, "SSH_CREDENTIAL_UNAVAILABLE")
		return
	}
	_, _, rev, e = s.readSSH(a.ConnectionID)
	if e != nil || rev == "" {
		fail(503, "SSH_CREDENTIAL_UNAVAILABLE")
		return
	}
	reply(w, r, 200, sshCredentialResult{State: "stored", Method: a.Profile.Method, Revision: rev, Fingerprint: fp, Enabled: true})
}

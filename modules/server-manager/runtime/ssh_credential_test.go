package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"golang.org/x/crypto/ssh"
)

func TestW45CSSHCredentialLifecycle(t *testing.T) {
	root := t.TempDir()
	s := credentialStore{dir: filepath.Join(root, "vault")}
	key := hostTrustSigner(t).PublicKey()
	fp := ssh.FingerprintSHA256(key)
	calls := 0
	h := &hostTrust{dir: filepath.Join(root, "trust"), observe: func(context.Context, binding) (ssh.PublicKey, error) { calls++; return key, nil }}
	state := sshFixtureState(t, "vps.example", true)
	secret := sshCredentialProfile{Username: "rf-test-user", Method: "password", Password: "fixture-secret-not-a-real-password"}
	act := func(st contract.State, a sshCredentialRequest, auth bool, want int) sshCredentialResult {
		t.Helper()
		a.ConnectionID = sshFixtureID
		a.Confirm = sshFixtureID
		if a.ETag == "" {
			a.ETag = "fixture-etag"
		}
		body, e := json.Marshal(a)
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(http.MethodPost, "/v1/ssh-credential", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		}
		w := httptest.NewRecorder()
		s.sshAction(h, fixed{state: st}, w, r)
		if w.Code != want {
			t.Fatalf("%s: %d != %d", a.Action, w.Code, want)
		}
		if strings.Contains(w.Body.String(), secret.Password) || strings.Contains(w.Body.String(), secret.Username) || strings.Contains(w.Body.String(), "privateKey") || strings.Contains(w.Body.String(), "passphrase") {
			t.Fatal("secret projected")
		}
		var result sshCredentialResult
		if want == 200 {
			if json.Unmarshal(w.Body.Bytes(), &result) != nil {
				t.Fatal("bad result")
			}
		}
		return result
	}
	status := sshCredentialRequest{Action: "status"}
	if got := act(state, status, true, 200); got.State != "trust-required" {
		t.Fatal(got.State)
	}
	if _, e := os.Lstat(s.dir); !os.IsNotExist(e) {
		t.Fatal("status created vault")
	}
	save := sshCredentialRequest{Action: "save", Fingerprint: fp, Profile: &secret}
	act(state, save, false, 403)
	act(state, save, true, 409)
	trustHTTP(t, h, state, "trust", fp, "fixture-etag", true, 200)
	if got := act(state, status, true, 200); got.State != "empty" || got.Fingerprint != fp {
		t.Fatal(got.State)
	}
	act(sshFixtureState(t, "vps.example", false), save, true, 409)
	stale := save
	stale.ETag = "stale"
	act(state, stale, true, 409)
	got := act(state, save, true, 200)
	if got.State != "stored" || got.Revision == "" || got.Method != "password" {
		t.Fatal("store failed")
	}
	if calls != 1 {
		t.Fatal("credential management performed network access")
	}
	raw, e := os.ReadFile(s.sshPath(sshFixtureID))
	if e != nil || bytes.Contains(raw, []byte(secret.Password)) || bytes.Contains(raw, []byte(secret.Username)) {
		t.Fatal("plaintext on disk")
	}
	fi, e := os.Lstat(s.sshPath(sshFixtureID))
	if e != nil || !safeOwner(fi, 0600, false) {
		t.Fatal("record mode")
	}
	_, p, rev, e := s.readSSH(sshFixtureID)
	if e != nil || p != secret || rev != got.Revision {
		t.Fatal("roundtrip failed")
	}
	act(state, save, true, 409)
	if o := act(sshFixtureState(t, "changed.example", true), status, true, 200); o.State != "binding-changed" {
		t.Fatal(o.State)
	}
	save.Revision = rev
	act(sshFixtureState(t, "changed.example", true), save, true, 409)
	secret2 := sshCredentialProfile{Username: "rf-test-user", Method: "private-key", PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nZml4dHVyZQ==\n-----END OPENSSH PRIVATE KEY-----", Passphrase: "fixture-passphrase"}
	save.Profile = &secret2
	got = act(state, save, true, 200)
	if got.Method != "private-key" || got.Revision == rev {
		t.Fatal("replacement")
	}
	act(state, sshCredentialRequest{Action: "remove", Revision: rev}, true, 409)
	trustHTTP(t, h, state, "forget", fp, "fixture-etag", true, 200)
	if o := act(state, status, true, 200); o.State != "binding-changed" {
		t.Fatal(o.State)
	}
	act(state, sshCredentialRequest{Action: "remove", Revision: got.Revision}, true, 200)
	if _, e = os.Lstat(s.sshPath(sshFixtureID)); !os.IsNotExist(e) {
		t.Fatal("record not removed")
	}
}

func TestW45CSSHVaultIsolationAndLostKey(t *testing.T) {
	s := credentialStore{dir: filepath.Join(t.TempDir(), "vault")}
	st := sshFixtureState(t, "vps.example", true)
	b, _, ok := sshConnectionBinding(st, sshFixtureID)
	if !ok {
		t.Fatal("binding")
	}
	fp := ssh.FingerprintSHA256(hostTrustSigner(t).PublicKey())
	p := sshCredentialProfile{Username: "root", Method: "password", Password: "fixture"}
	if s.writeSSH(b, fp, p) != nil {
		t.Fatal("seal")
	}
	// The RFS reader cannot consume an SSH record, even on the same connection ID.
	if _, e := s.load(b); e == nil {
		t.Fatal("cross purpose load")
	}
	if s.remove(b.ConnectionID) != nil {
		t.Fatal("RFS remove")
	}
	if _, _, _, e := s.readSSH(b.ConnectionID); e != nil {
		t.Fatal("RFS remove touched SSH")
	}
	raw, e := os.ReadFile(s.sshPath(b.ConnectionID))
	if e != nil {
		t.Fatal(e)
	}
	var rec sshCredentialRecord
	if json.Unmarshal(raw, &rec) != nil {
		t.Fatal("record")
	}
	rec.Fingerprint = ssh.FingerprintSHA256(hostTrustSigner(t).PublicKey())
	tampered, _ := json.Marshal(rec)
	if os.WriteFile(s.sshPath(b.ConnectionID), tampered, 0600) != nil {
		t.Fatal("tamper")
	}
	if _, _, _, e := s.readSSH(b.ConnectionID); e == nil {
		t.Fatal("AAD not enforced")
	}
	if os.WriteFile(s.sshPath(b.ConnectionID), raw, 0600) != nil || os.Remove(filepath.Join(s.dir, vaultKeyName)) != nil {
		t.Fatal("fixture")
	}
	if _, e := s.vaultKey(true); e == nil {
		t.Fatal("lost key recreated in presence of SSH ciphertext")
	}
	if s.writeSSH(b, fp, p) == nil {
		t.Fatal("overwrote orphan ciphertext")
	}
	if _, e := os.Lstat(filepath.Join(s.dir, vaultKeyName)); !os.IsNotExist(e) {
		t.Fatal("key recreated")
	}
}

func TestW45CSSHProfileValidation(t *testing.T) {
	for _, p := range []sshCredentialProfile{{Username: "root", Method: "password"}, {Username: "root", Method: "password", Password: "x", Passphrase: "x"}, {Username: "bad user", Method: "password", Password: "x"}, {Username: "root", Method: "private-key", PrivateKey: "bad"}, {Username: "root", Method: "password", Password: strings.Repeat("x", 1025)}} {
		if validSSHProfile(p) {
			t.Fatal("invalid profile accepted")
		}
	}
}

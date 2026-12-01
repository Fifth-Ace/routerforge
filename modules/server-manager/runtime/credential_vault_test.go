package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func vaultFixture(t *testing.T) (credentialStore, binding, string) {
	t.Helper()
	s := credentialStore{dir: filepath.Join(t.TempDir(), "private")}
	b, ok := connectionBinding(monitorState(t, true), fixtureConnection)
	if !ok {
		t.Fatal("fixture binding")
	}
	p, e := s.path(b.ConnectionID)
	if e != nil {
		t.Fatal(e)
	}
	return s, b, p
}
func vaultBytes(t *testing.T, p string) []byte {
	t.Helper()
	raw, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}
func vaultPut(t *testing.T, p string, v any) {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func vaultEnvelope(t *testing.T, p string) sealedCredential {
	t.Helper()
	var x sealedCredential
	if e := strictJSON(bytes.NewReader(vaultBytes(t, p)), &x); e != nil {
		t.Fatal(e)
	}
	return x
}
func TestVaultEncryptedRecordsAndBinding(t *testing.T) {
	s, b, p := vaultFixture(t)
	if e := s.save(b, testToken); e != nil {
		t.Fatal(e)
	}
	first := vaultEnvelope(t, p)
	if first.Version != 1 || bytes.Contains(vaultBytes(t, p), []byte(testToken)) {
		t.Fatal("plaintext or incorrect envelope")
	}
	key := filepath.Join(s.dir, vaultKeyName)
	st, e := os.Stat(key)
	if e != nil || st.Mode().Perm() != 0600 || st.Size() != 32 {
		t.Fatal("unsafe key")
	}
	if got, e := s.load(b); e != nil || got != testToken {
		t.Fatal("roundtrip")
	}
	if e := s.save(b, testToken); e != nil {
		t.Fatal(e)
	}
	next := vaultEnvelope(t, p)
	if bytes.Equal(first.Nonce, next.Nonce) || bytes.Equal(first.Ciphertext, next.Ciphertext) {
		t.Fatal("nonce reused")
	}
	for _, change := range []func(*binding){func(b *binding) { b.Host = "changed.example" }, func(b *binding) { b.Port++ }, func(b *binding) { b.DeviceID = "00000000-0000-4000-8000-000000000033" }, func(b *binding) { b.EndpointID = "00000000-0000-4000-8000-000000000044" }} {
		wrong := b
		change(&wrong)
		if _, e := s.load(wrong); e == nil {
			t.Fatal("binding mismatch accepted")
		}
		forged := next
		forged.Binding = wrong
		vaultPut(t, p, forged)
		if _, e := s.load(wrong); e == nil {
			t.Fatal("binding substitution accepted")
		}
		vaultPut(t, p, next)
	}
	next.Ciphertext[0] ^= 1
	vaultPut(t, p, next)
	if _, e := s.load(b); e == nil {
		t.Fatal("tampering accepted")
	}
}
func TestVaultLegacyMigration(t *testing.T) {
	s, b, p := vaultFixture(t)
	if e := s.directory(true); e != nil {
		t.Fatal(e)
	}
	vaultPut(t, p, credential{b, testToken})
	old := vaultBytes(t, p)
	wrong := b
	wrong.Host = "other.example"
	if _, e := s.load(wrong); e == nil || !bytes.Equal(old, vaultBytes(t, p)) {
		t.Fatal("unexpected legacy rebind")
	}
	if _, e := os.Stat(filepath.Join(s.dir, vaultKeyName)); !os.IsNotExist(e) {
		t.Fatal("key created for mismatched binding")
	}
	if got, e := s.load(b); e != nil || got != testToken {
		t.Fatal("migration failed")
	}
	if bytes.Contains(vaultBytes(t, p), []byte(testToken)) {
		t.Fatal("legacy plaintext retained")
	}
	saved := vaultBytes(t, p)
	if got, e := s.load(b); e != nil || got != testToken || !bytes.Equal(saved, vaultBytes(t, p)) {
		t.Fatal("migration not idempotent")
	}
}
func TestVaultMissingKeyAndCorruptKey(t *testing.T) {
	s, b, p := vaultFixture(t)
	if e := s.save(b, testToken); e != nil {
		t.Fatal(e)
	}
	old := vaultBytes(t, p)
	key := filepath.Join(s.dir, vaultKeyName)
	if e := os.Remove(key); e != nil {
		t.Fatal(e)
	}
	if _, e := s.load(b); e == nil {
		t.Fatal("missing key accepted")
	}
	if e := s.save(b, testToken); e == nil {
		t.Fatal("lost key regenerated over ciphertext")
	}
	if _, e := os.Stat(key); !os.IsNotExist(e) {
		t.Fatal("new key created")
	}
	if !bytes.Equal(old, vaultBytes(t, p)) {
		t.Fatal("ciphertext overwritten")
	}
	if e := os.WriteFile(key, []byte("short"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.save(b, testToken); e == nil {
		t.Fatal("malformed key accepted")
	}
}
func TestVaultLegacyFailurePreservesFile(t *testing.T) {
	s, b, p := vaultFixture(t)
	if e := s.directory(true); e != nil {
		t.Fatal(e)
	}
	vaultPut(t, p, credential{b, testToken})
	old := vaultBytes(t, p)
	key := filepath.Join(s.dir, vaultKeyName)
	outside := filepath.Join(t.TempDir(), "outside")
	if e := os.WriteFile(outside, bytes.Repeat([]byte{1}, 32), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, key); e != nil {
		t.Fatal(e)
	}
	if _, e := s.load(b); e == nil || !bytes.Equal(old, vaultBytes(t, p)) {
		t.Fatal("unsafe key migration")
	}
	if e := os.Remove(key); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(key, bytes.Repeat([]byte{2}, 32), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := s.load(b); e == nil || !bytes.Equal(old, vaultBytes(t, p)) {
		t.Fatal("broad key permissions accepted")
	}
}
func TestVaultConcurrentMigration(t *testing.T) {
	s, b, p := vaultFixture(t)
	if e := s.directory(true); e != nil {
		t.Fatal(e)
	}
	vaultPut(t, p, credential{b, testToken})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, e := s.load(b); e != nil || got != testToken {
				t.Error("parallel migration")
			}
		}()
	}
	wg.Wait()
	if bytes.Contains(vaultBytes(t, p), []byte(testToken)) {
		t.Fatal("plaintext")
	}
	if e := s.save(b, strings.Repeat("z", 43)); e != nil {
		t.Fatal(e)
	}
	if got, e := s.load(b); e != nil || got != strings.Repeat("z", 43) {
		t.Fatal("rotation")
	}
	if e := s.remove(b.ConnectionID); e != nil {
		t.Fatal(e)
	}
	if _, e := s.load(b); e == nil {
		t.Fatal("removed token")
	}
}

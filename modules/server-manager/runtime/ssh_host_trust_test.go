package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"golang.org/x/crypto/ssh"
)

const sshFixtureID = "00000000-0000-4000-8000-000000000002"

func hostTrustSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	s, e := ssh.NewSignerFromKey(priv)
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func sshFixtureState(t *testing.T, host string, enabled bool) contract.State {
	t.Helper()
	var c map[string]any
	if e := json.Unmarshal(testCatalogue(t), &c); e != nil {
		t.Fatal(e)
	}
	row := c["connections"].([]any)[0].(map[string]any)
	row["protocol"], row["adapterId"], row["purpose"], row["transport"], row["enabled"] = "ssh", "ssh-linux", "terminal", "direct", enabled
	ep := row["endpoints"].([]any)[0].(map[string]any)
	ep["scheme"], ep["port"], ep["host"] = "ssh", 2202, host
	delete(ep, "publicPath")
	c["checkPolicies"] = []any{}
	raw, e := json.Marshal(c)
	if e != nil {
		t.Fatal(e)
	}
	if e = contract.ValidateCatalog(raw); e != nil {
		t.Fatal(e)
	}
	return contract.State{Current: contract.Revision{Generation: 1, ETag: "fixture-etag", Catalog: raw}}
}

func trustHTTP(t *testing.T, h *hostTrust, s contract.State, action, fp, etag string, auth bool, want int) hostTrustResult {
	t.Helper()
	body, e := json.Marshal(hostTrustRequest{ConnectionID: sshFixtureID, ETag: etag, Confirm: sshFixtureID, Action: action, Fingerprint: fp})
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/ssh-host-trust", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if auth {
		r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
	}
	w := httptest.NewRecorder()
	h.action(fixed{state: s}, w, r)
	if w.Code != want {
		t.Fatalf("%s: %d != %d: %s", action, w.Code, want, w.Body.String())
	}
	var out hostTrustResult
	if want == 200 {
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
	}
	return out
}

func TestW45BSSHTrustLifecycle(t *testing.T) {
	a, b := hostTrustSigner(t).PublicKey(), hostTrustSigner(t).PublicKey()
	fp, fp2 := ssh.FingerprintSHA256(a), ssh.FingerprintSHA256(b)
	current := a
	calls := 0
	dir := filepath.Join(t.TempDir(), "trust")
	h := &hostTrust{dir: dir, observe: func(_ context.Context, target binding) (ssh.PublicKey, error) {
		calls++
		if target.Host != "vps.example" || target.Port != 2202 {
			t.Fatal(target)
		}
		return current, nil
	}}
	s := sshFixtureState(t, "vps.example", true)
	act := func(action, f string, want int) hostTrustResult {
		return trustHTTP(t, h, s, action, f, "fixture-etag", true, want)
	}
	if o := act("status", "", 200); o.State != "untrusted" || !o.Enabled {
		t.Fatal(o)
	}
	trustHTTP(t, h, s, "probe", "", "fixture-etag", false, 403)
	trustHTTP(t, h, s, "probe", "", "stale", true, 409)
	trustHTTP(t, h, sshFixtureState(t, "vps.example", false), "probe", "", "fixture-etag", true, 409)
	if calls != 0 {
		t.Fatal("implicit or unauthorized network access")
	}
	if _, e := os.Lstat(dir); !os.IsNotExist(e) {
		t.Fatal("read created trust directory")
	}
	if o := act("probe", "", 200); o.State != "untrusted" || o.ObservedFingerprint != fp {
		t.Fatal(o)
	}
	current = b // simulated substitution between observation and confirmation
	act("trust", fp, 409)
	if _, e := os.Lstat(dir); !os.IsNotExist(e) {
		t.Fatal("mismatch persisted trust")
	}
	current = a
	if o := act("trust", fp, 200); o.State != "match" || o.StoredFingerprint != fp {
		t.Fatal(o)
	}
	st, e := os.Lstat(dir)
	if e != nil || !safeOwner(st, 0700, true) {
		t.Fatal("unsafe trust directory", e)
	}
	st, e = os.Lstat(h.recordPath(sshFixtureID))
	if e != nil || !safeOwner(st, 0600, false) {
		t.Fatal("unsafe trust record", e)
	}
	// Reload the record with a fresh service instance, no network on status.
	h = &hostTrust{dir: dir, observe: h.observe}
	if o := act("status", "", 200); o.State != "trusted" || o.ObservedFingerprint != "" {
		t.Fatal(o)
	}
	bound, _, ok := sshConnectionBinding(s, sshFixtureID)
	if !ok {
		t.Fatal("binding")
	}
	cb := h.trustedHostKeyCallback(bound)
	if cb("", nil, a) != nil || cb("", nil, b) == nil {
		t.Fatal("callback trust bypass")
	}
	current = b
	if o := act("probe", "", 200); o.State != "changed" || o.StoredFingerprint != fp || o.ObservedFingerprint != fp2 {
		t.Fatal(o)
	}
	act("trust", fp2, 409)
	act("forget", fp2, 409)
	changed := sshFixtureState(t, "new.example", true)
	if o := trustHTTP(t, h, changed, "status", "", "fixture-etag", true, 200); o.State != "binding-changed" {
		t.Fatal(o)
	}
	newBinding, _, ok := sshConnectionBinding(changed, sshFixtureID)
	if !ok || h.trustedHostKeyCallback(newBinding)("", nil, a) == nil {
		t.Fatal("endpoint change reused trust")
	}
	if o := act("forget", fp, 200); o.State != "untrusted" || o.StoredFingerprint != "" {
		t.Fatal(o)
	}
	if cb("", nil, a) == nil {
		t.Fatal("revoked key accepted")
	}
	if o := act("trust", fp2, 200); o.State != "match" || o.StoredFingerprint != fp2 {
		t.Fatal(o)
	}
}

func TestW45BSSHTrustCorruptionAndBusy(t *testing.T) {
	key := hostTrustSigner(t).PublicKey()
	dir := filepath.Join(t.TempDir(), "trust")
	h := &hostTrust{dir: dir, observe: func(context.Context, binding) (ssh.PublicKey, error) { return key, nil }}
	s := sshFixtureState(t, "vps.example", true)
	fp := ssh.FingerprintSHA256(key)
	h.mu.Lock()
	trustHTTP(t, h, s, "status", "", "fixture-etag", true, 429)
	h.mu.Unlock()
	trustHTTP(t, h, s, "trust", fp, "fixture-etag", true, 200)
	if e := os.Chmod(h.recordPath(sshFixtureID), 0644); e != nil {
		t.Fatal(e)
	}
	trustHTTP(t, h, s, "status", "", "fixture-etag", true, 503)
	trustHTTP(t, h, s, "trust", fp, "fixture-etag", true, 503)
	if e := os.Remove(h.recordPath(sshFixtureID)); e != nil {
		t.Fatal(e)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if e := os.WriteFile(outside, []byte("unchanged"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, h.recordPath(sshFixtureID)); e != nil {
		t.Fatal(e)
	}
	trustHTTP(t, h, s, "forget", fp, "fixture-etag", true, 503)
	if got, e := os.ReadFile(outside); e != nil || string(got) != "unchanged" {
		t.Fatal("symlink modified", e)
	}
}

func TestW45BSSHProbeStopsBeforeAuthentication(t *testing.T) {
	signer := hostTrustSigner(t)
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	var authCalls atomic.Int32
	srv := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
		authCalls.Add(1)
		return nil, errHostKeyUntrusted
	}, AuthLogCallback: func(ssh.ConnMetadata, string, error) { authCalls.Add(1) }}
	srv.AddHostKey(signer)
	done := make(chan error, 1)
	go func() {
		c, e := l.Accept()
		if e != nil {
			done <- e
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(4 * time.Second))
		sc, _, _, e := ssh.NewServerConn(c, srv)
		if sc != nil {
			_ = sc.Close()
		}
		done <- e
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, e := (&net.Dialer{}).DialContext(ctx, "tcp", l.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	observed, e := inspectSSHConnection(ctx, c, l.Addr().String())
	if e != nil || !bytes.Equal(observed.Marshal(), signer.PublicKey().Marshal()) {
		t.Fatal("signed host key not observed", e)
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("probe established authenticated session")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server probe did not terminate")
	}
	if authCalls.Load() != 0 {
		t.Fatal("probe entered user authentication")
	}
}

func TestW45BSSHTrustHandlerGuard(t *testing.T) {
	s := sshFixtureState(t, "vps.example", true)
	h := handler(fixed{state: s}, newMonitor())
	for _, p := range []string{"/v1/ssh-host-trust?x=1", "/v1/ssh-host-trust/", "/v1/ssh"} {
		if w := request(h, "POST", p); w.Code != 405 {
			t.Fatal(p, w.Code)
		}
	}
	if w := request(h, "POST", "/v1/ssh-host-trust"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request(h, "GET", "/v1/ssh-host-trust"); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestW45BSSHTrustRejectMalformedBody(t *testing.T) {
	s := sshFixtureState(t, "vps.example", true)
	h := &hostTrust{dir: filepath.Join(t.TempDir(), "trust"), observe: func(context.Context, binding) (ssh.PublicKey, error) {
		t.Fatal("malformed request attempted a network probe")
		return nil, nil
	}}
	for _, raw := range []string{`{"connectionId":"` + sshFixtureID + `","etag":"fixture-etag","confirm":"` + sshFixtureID + `","action":"probe","action":"status","fingerprint":""}`, `{"connectionId":"` + sshFixtureID + `","etag":"fixture-etag","confirm":"` + sshFixtureID + `","action":"probe","fingerprint":"","host":"127.0.0.1"}`, `{"connectionId":"` + sshFixtureID + `","etag":"fixture-etag","confirm":"wrong","action":"probe","fingerprint":""}`} {
		r := httptest.NewRequest(http.MethodPost, "/v1/ssh-host-trust", bytes.NewBufferString(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		w := httptest.NewRecorder()
		h.action(fixed{state: s}, w, r)
		if w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestW45BSSHProbeDeadline(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	key, e := inspectSSHConnection(ctx, a, "fixture:22")
	if e == nil || key != nil || time.Since(start) > 2*time.Second {
		t.Fatal("unresponsive peer not bounded", e)
	}
}

func TestW45BTrustKeyWireRestriction(t *testing.T) {
	key := hostTrustSigner(t).PublicKey()
	raw := key.Marshal()
	if _, err := parseTrustKey(raw); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, raw[:50], append(append([]byte(nil), raw...), 0), append([]byte("\x00\x00\x00\x07ssh-rsa"), make([]byte, 40)...)} {
		if _, err := parseTrustKey(bad); err == nil {
			t.Fatal("invalid key accepted")
		}
	}
	if len(sshHostAlgorithms) != 1 || sshHostAlgorithms[0] != ssh.KeyAlgoED25519 {
		t.Fatal("host algorithm scope changed")
	}
}

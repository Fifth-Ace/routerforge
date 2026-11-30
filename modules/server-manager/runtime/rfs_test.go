package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fixtureConnection = "00000000-0000-4000-8000-000000000002"

var testToken = strings.Repeat("x", 43)

func TestRFSCredentialBindingAndAPI(t *testing.T) {
	state := monitorState(t, true)
	m := newMonitor()
	m.credentials.dir = filepath.Join(t.TempDir(), "credentials")
	b, ok := connectionBinding(state, fixtureConnection)
	if !ok {
		t.Fatal("binding unavailable")
	}
	h := handler(fixed{state: state}, m)
	write := func(action, etag, token string, auth bool) *httptest.ResponseRecorder {
		payload, _ := json.Marshal(map[string]string{"connectionId": fixtureConnection, "etag": etag, "action": action, "confirm": fixtureConnection, "token": token})
		req := httptest.NewRequest("POST", "/v1/rfs-credential", bytes.NewReader(payload))
		if auth {
			req.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if strings.Contains(w.Body.String(), testToken) {
			t.Fatal("secret reflected")
		}
		return w
	}
	if w := write("save", state.Current.ETag, testToken, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := write("save", "stale", testToken, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := write("save", state.Current.ETag, "invalid", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := write("save", state.Current.ETag, testToken, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if got, e := m.credentials.load(b); e != nil || got != testToken {
		t.Fatal("load failed")
	}
	for _, p := range []struct {
		path string
		mode os.FileMode
	}{{m.credentials.dir, 0700}, {filepath.Join(m.credentials.dir, fixtureConnection+".json"), 0600}} {
		st, e := os.Lstat(p.path)
		if e != nil || st.Mode().Perm() != p.mode {
			t.Fatal("unsafe permission")
		}
	}
	changed := b
	changed.Host = "other.example"
	if _, e := m.credentials.load(changed); e == nil {
		t.Fatal("token re-bound")
	}
	w := request(h, "GET", "/v1/devices")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"credentialConfigured":true`) || strings.Contains(w.Body.String(), testToken) {
		t.Fatal("bad projection")
	}
	if w := request(h, "GET", "/v1/rfs-credential"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := write("remove", state.Current.ETag, "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, e := m.credentials.load(b); e == nil {
		t.Fatal("token still usable")
	}
	// Refuse symlinks and broad permissions, never write outside the store.
	outside := filepath.Join(t.TempDir(), "outside")
	if e := os.WriteFile(outside, []byte("untouched"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(m.credentials.dir, fixtureConnection+".json")); e != nil {
		t.Fatal(e)
	}
	if e := m.credentials.save(b, testToken); e == nil {
		t.Fatal("symlink accepted")
	}
	if got, e := os.ReadFile(outside); e != nil || string(got) != "untouched" {
		t.Fatal("outside modified")
	}
}
func TestRFSTLSAndContract(t *testing.T) {
	state := monitorState(t, true)
	ts, _, e := targets(state)
	if e != nil || len(ts) != 1 {
		t.Fatal(e)
	}
	x := ts[0]
	raw, e := os.ReadFile("../../../internal/platform/contract/golden.json")
	if e != nil {
		t.Fatal(e)
	}
	var d struct {
		Snapshots []struct {
			Metrics json.RawMessage `json:"metrics"`
		} `json:"snapshots"`
	}
	if e = json.Unmarshal(raw, &d); e != nil {
		t.Fatal(e)
	}
	mode := "ok"
	called := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if r.URL.Path != "/api/v1/status" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("unexpected request")
		}
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "redirect":
			http.Redirect(w, r, "/other", 302)
		case "auth":
			w.WriteHeader(401)
		case "rate":
			w.WriteHeader(429)
		case "bad":
			_, _ = w.Write([]byte(`{"schemaVersion":1,"metrics":{}}`))
		case "large":
			_, _ = w.Write(bytes.Repeat([]byte{'x'}, 33<<10))
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"schemaVersion": 1, "observedAt": time.Now().UTC().Format(time.RFC3339), "metrics": d.Snapshots[0].Metrics, "capabilities": []string{"metrics.system"}, "partial": false})
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	x.C.Endpoints[0].Host = "example.com"
	x.C.Endpoints[0].Port = port
	x.E = x.C.Endpoints[0]
	resolver := func(context.Context, string) (netip.Addr, error) { return netip.MustParseAddr("127.0.0.1"), nil }
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	trusted := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "example.com"}
	// httptest certificate has DNS example.com; normal production config uses URL host.
	for _, tc := range []struct {
		mode, status string
		code         int
	}{{"ok", "up", 200}, {"redirect", "http-error", 302}, {"auth", "auth-error", 401}, {"rate", "rate-limited", 429}, {"bad", "invalid-response", 200}, {"large", "invalid-response", 200}} {
		mode = tc.mode
		before := called
		got := probeRFS(context.Background(), x, testToken, resolver, trusted)
		if got.Status != tc.status || got.HTTPStatus != tc.code || called != before+1 {
			t.Fatal(tc.mode, got, called-before)
		}
		if tc.mode == "ok" && len(got.Metrics) == 0 {
			t.Fatal("metrics absent")
		}
		if tc.mode != "ok" && len(got.Metrics) != 0 {
			t.Fatal("invalid metrics retained")
		}
	}
	before := called
	got := probeRFS(context.Background(), x, testToken, resolver, nil)
	if got.Status != "down" || called != before {
		t.Fatal("untrusted TLS received token")
	}
	x.C.Protocol = "http"
	got = probeRFS(context.Background(), x, testToken, resolver, trusted)
	if got.Error != "RFS_INVALID_TARGET" || called != before {
		t.Fatal("plaintext target accepted")
	}
}
func TestRFSOptInWithoutCredential(t *testing.T) {
	m := newMonitor()
	m.credentials.dir = filepath.Join(t.TempDir(), "credentials")
	s := monitorState(t, false)
	ts, _, e := targets(s)
	if e != nil || len(ts) != 0 {
		t.Fatal("disabled check admitted")
	}
	s = monitorState(t, true)
	ts, _, e = targets(s)
	if e != nil || len(ts) != 1 {
		t.Fatal(e)
	}
	got := m.probe(context.Background(), ts[0])
	if got.Status != "credentials-required" {
		t.Fatal(got)
	}
	if _, e := os.Lstat(m.credentials.dir); !os.IsNotExist(e) {
		t.Fatal("polling created credential storage")
	}
}
func TestRFSPrivateStoreOutsidePortableRoot(t *testing.T) {
	if strings.HasPrefix(rfsCredentialDir, "/opt/etc/routerforge/") {
		t.Fatal("portable backup captures private store")
	}
}

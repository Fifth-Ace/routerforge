package main

// Local, purpose-scoped RFS token store. It is not the future general Vault.
// Tokens never enter the shared catalogue or the API projection.
import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

const rfsCredentialDir = "/opt/etc/routerforge-server-manager-private"

var rfsID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var rfsToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
var errCredential = errors.New("RFS_CREDENTIAL_UNAVAILABLE")

type credentialStore struct{ dir string }
type binding struct {
	ConnectionID string `json:"connectionId"`
	DeviceID     string `json:"deviceId"`
	EndpointID   string `json:"endpointId"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
}
type credential struct {
	Binding binding `json:"binding"`
	Token   string  `json:"token"`
}

func rfsConnection(c checkConnection) bool {
	if c.AdapterID != "rfs-api" || c.Protocol != "https" || c.Purpose != "monitor" || c.CredentialRef != nil || len(c.Endpoints) != 1 {
		return false
	}
	e := c.Endpoints[0]
	return e.Scheme == "https" && e.TrustProfileRef == nil && (e.PublicPath == "" || e.PublicPath == "/" || e.PublicPath == "/api") && e.Port > 0 && e.Port <= 65535 && rfsID.MatchString(c.ID) && rfsID.MatchString(c.DeviceID) && rfsID.MatchString(e.ID)
}
func bind(c checkConnection) binding {
	e := c.Endpoints[0]
	return binding{c.ID, c.DeviceID, e.ID, e.Host, e.Port}
}
func connectionBinding(s contract.State, id string) (binding, bool) {
	if contract.ValidateCatalog(s.Current.Catalog) != nil {
		return binding{}, false
	}
	var d struct{ Connections []checkConnection }
	if json.Unmarshal(s.Current.Catalog, &d) != nil {
		return binding{}, false
	}
	for _, c := range d.Connections {
		if c.ID == id && rfsConnection(c) {
			return bind(c), true
		}
	}
	return binding{}, false
}
func safeOwner(st os.FileInfo, mode os.FileMode, directory bool) bool {
	if st == nil || st.Mode().Perm() != mode || st.IsDir() != directory || (!directory && !st.Mode().IsRegular()) {
		return false
	}
	uid, ok := st.Sys().(*syscall.Stat_t)
	return ok && uid.Uid == uint32(os.Geteuid())
}
func (s credentialStore) directory(create bool) error {
	// Kept outside /opt/etc/routerforge: portable configuration and Config Vault
	// backups walk that tree. The parent is root-controlled Entware etc. Refuse
	// a symlink, non-owner or group/world-writable parent before creating files.
	parent, e := os.Lstat(filepath.Dir(s.dir))
	if e != nil || !parent.IsDir() || parent.Mode().Perm()&022 != 0 {
		return errCredential
	}
	uid, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || uid.Uid != uint32(os.Geteuid()) {
		return errCredential
	}
	if create {
		if e = os.Mkdir(s.dir, 0700); e != nil && !os.IsExist(e) {
			return errCredential
		}
	}
	st, e := os.Lstat(s.dir)
	if e != nil || !safeOwner(st, 0700, true) {
		return errCredential
	}
	return nil
}
func (s credentialStore) path(id string) (string, error) {
	if !rfsID.MatchString(id) {
		return "", errCredential
	}
	return filepath.Join(s.dir, id+".json"), nil
}
func strictJSON(r io.Reader, d any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if e := dec.Decode(d); e != nil {
		return e
	}
	if dec.Decode(new(any)) != io.EOF {
		return errCredential
	}
	return nil
}
func (s credentialStore) load(b binding) (string, error) {
	p, e := s.path(b.ConnectionID)
	if e != nil || s.directory(false) != nil {
		return "", errCredential
	}
	st, e := os.Lstat(p)
	if e != nil || !safeOwner(st, 0600, false) || st.Size() > 2048 {
		return "", errCredential
	}
	f, e := os.Open(p)
	if e != nil {
		return "", errCredential
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		return "", errCredential
	}
	var c credential
	if strictJSON(io.LimitReader(f, 2049), &c) != nil || c.Binding != b || !rfsToken.MatchString(c.Token) {
		return "", errCredential
	}
	return c.Token, nil
}
func (s credentialStore) save(b binding, token string) error {
	p, e := s.path(b.ConnectionID)
	if e != nil || !rfsToken.MatchString(token) || s.directory(true) != nil {
		return errCredential
	}
	if st, e := os.Lstat(p); e == nil {
		if !safeOwner(st, 0600, false) {
			return errCredential
		}
	} else if !os.IsNotExist(e) {
		return errCredential
	}
	f, e := os.CreateTemp(s.dir, ".rfs-")
	if e != nil {
		return errCredential
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if json.NewEncoder(f).Encode(credential{b, token}) != nil || f.Sync() != nil || f.Close() != nil || os.Rename(f.Name(), p) != nil {
		return errCredential
	}
	return nil
}
func (s credentialStore) remove(id string) error {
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
	return os.Remove(p)
}
func (m *monitor) configured(s contract.State, id string) bool {
	b, ok := connectionBinding(s, id)
	if !ok {
		return false
	}
	_, e := m.credentials.load(b)
	return e == nil
}
func (m *monitor) credentialAction(store catalogueReader, w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		reply(w, r, 403, map[string]string{"error": "RFS_ROOT_SESSION_REQUIRED"})
		return
	}
	var a struct {
		ConnectionID string `json:"connectionId"`
		ETag         string `json:"etag"`
		Action       string `json:"action"`
		Confirm      string `json:"confirm"`
		Token        string `json:"token"`
	}
	if strictJSON(http.MaxBytesReader(w, r.Body, 4096), &a) != nil || !rfsID.MatchString(a.ConnectionID) || a.Confirm != a.ConnectionID || (a.Action != "save" && a.Action != "remove") || (a.Action == "remove" && a.Token != "") {
		reply(w, r, 400, map[string]string{"error": "RFS_INVALID_REQUEST"})
		return
	}
	m.credMu.Lock()
	defer m.credMu.Unlock()
	s, e := store.Get()
	if e != nil || s.Current.ETag != a.ETag {
		reply(w, r, 409, map[string]string{"error": "RFS_CATALOG_CHANGED"})
		return
	}
	b, ok := connectionBinding(s, a.ConnectionID)
	if !ok && a.Action == "save" {
		reply(w, r, 400, map[string]string{"error": "RFS_HTTPS_CONNECTION_REQUIRED"})
		return
	}
	if a.Action == "save" {
		e = m.credentials.save(b, a.Token)
	} else {
		e = m.credentials.remove(a.ConnectionID)
	}
	if e != nil {
		reply(w, r, 400, map[string]string{"error": "RFS_CREDENTIAL_UNAVAILABLE"})
		return
	}
	m.clear()
	reply(w, r, 200, map[string]bool{"ok": true})
}
func (m *monitor) probe(ctx context.Context, t target) sample {
	if t.C.AdapterID != "rfs-api" {
		return probe(ctx, t)
	}
	if !rfsConnection(t.C) {
		return sample{At: time.Now().UTC(), Status: "unsupported", Error: "RFS_HTTPS_CONNECTION_REQUIRED"}
	}
	token, e := m.credentials.load(bind(t.C))
	if e != nil {
		return sample{At: time.Now().UTC(), Status: "credentials-required", Error: "RFS_CREDENTIAL_REQUIRED"}
	}
	return probeRFS(ctx, t, token, resolve, nil)
}

// Exact pinned address (from the existing SSRF-aware resolver), public PKI,
// no redirect, no proxy, no credentials on any plaintext connection.
func probeRFS(ctx context.Context, t target, token string, resolver func(context.Context, string) (netip.Addr, error), tlsConfig *tls.Config) (out sample) {
	start := time.Now()
	out = sample{At: start.UTC(), Status: "down"}
	defer func() { out.LatencyMs = time.Since(start).Milliseconds() }()
	if !rfsConnection(t.C) || !rfsToken.MatchString(token) {
		out.Error = "RFS_INVALID_TARGET"
		return
	}
	limit := t.P.TimeoutMs
	if t.C.TimeoutMs < limit {
		limit = t.C.TimeoutMs
	}
	if limit > 5000 {
		limit = 5000
	}
	if limit < 100 {
		limit = 100
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(limit)*time.Millisecond)
	defer cancel()
	ep := t.C.Endpoints[0]
	ip, e := resolver(ctx, ep.Host)
	if e != nil {
		out.Error = "RESOLVE_OR_ADDRESS_BLOCKED"
		return
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(ep.Port))
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10, TLSClientConfig: tlsConfig, DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(c, "tcp", addr)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port))+"/api/v1/status", nil)
	if e != nil {
		out.Error = "RFS_INVALID_TARGET"
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, e := client.Do(req)
	if e != nil {
		out.Error = "HTTP_OR_TLS_FAILED"
		return
	}
	defer resp.Body.Close()
	out.HTTPStatus = resp.StatusCode
	switch resp.StatusCode {
	case 401, 403:
		out.Status = "auth-error"
		out.Error = "RFS_AUTH_FAILED"
		return
	case 429:
		out.Status = "rate-limited"
		out.Error = "RFS_RATE_LIMIT"
		return
	case 200:
	default:
		out.Status = "http-error"
		out.Error = "RFS_HTTP_ERROR"
		return
	}
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		out.Status = "invalid-response"
		out.Error = "RFS_INVALID_RESPONSE"
		return
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (32<<10)+1))
	if e != nil || len(raw) > 32<<10 {
		out.Status = "invalid-response"
		out.Error = "RFS_INVALID_RESPONSE"
		return
	}
	var data struct {
		SchemaVersion int             `json:"schemaVersion"`
		ObservedAt    string          `json:"observedAt"`
		Metrics       json.RawMessage `json:"metrics"`
		Capabilities  []string        `json:"capabilities"`
		Partial       *bool           `json:"partial"`
	}
	if _, err := contract.Decode(raw); err != nil {
		out.Status = "invalid-response"
		out.Error = "RFS_INVALID_RESPONSE"
		return
	}
	if strictJSON(bytes.NewReader(raw), &data) != nil || data.SchemaVersion != 1 || data.Partial == nil || len(data.Capabilities) != 1 || data.Capabilities[0] != "metrics.system" || contract.ValidateMetrics(data.Metrics) != nil {
		out.Status = "invalid-response"
		out.Error = "RFS_INVALID_RESPONSE"
		return
	}
	observed, e := time.Parse(time.RFC3339, data.ObservedAt)
	if e != nil || !strings.HasSuffix(data.ObservedAt, "Z") || observed.After(start.Add(5*time.Minute)) || observed.Before(start.Add(-5*time.Minute)) {
		out.Status = "invalid-response"
		out.Error = "RFS_STALE_RESPONSE"
		return
	}
	// Reject a reflected token even when its ASCII characters are JSON-escaped.
	var metrics any
	if json.Unmarshal(data.Metrics, &metrics) != nil {
		return
	}
	canonical, e := json.Marshal(metrics)
	if e != nil || bytes.Contains(canonical, []byte(token)) {
		out.Status = "invalid-response"
		out.Error = "RFS_INVALID_RESPONSE"
		return
	}
	out.Status = "up"
	out.Metrics = canonical
	out.ObservedAt = data.ObservedAt
	out.Partial = *data.Partial
	return
}

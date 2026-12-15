package main

// Purpose-scoped RFS credentials use the local encrypted Server Manager vault.
// Tokens never enter the shared catalogue or the API projection.
import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
func (m *monitor) configured(s contract.State, id string) bool {
	b, ok := connectionBinding(s, id)
	if !ok {
		return false
	}
	_, e := m.credentials.load(b)
	return e == nil
}

// New RFS reports the scope of the authenticated token. The monitor-only
// credential is never promoted merely because it has the right syntax.
func rfsTransportError(e error) string {
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var record tls.RecordHeaderError
	var op *net.OpError
	var timeout net.Error
	switch {
	case errors.As(e, &unknown):
		return "RFS_TLS_UNTRUSTED"
	case errors.As(e, &hostname):
		return "RFS_TLS_NAME_MISMATCH"
	case errors.As(e, &invalid):
		return "RFS_TLS_CERTIFICATE_INVALID"
	case errors.As(e, &record):
		return "RFS_TLS_NOT_HTTPS"
	case errors.As(e, &timeout) && timeout.Timeout():
		return "RFS_CONNECTION_TIMEOUT"
	case errors.As(e, &op) && op.Op == "dial":
		return "RFS_TCP_UNAVAILABLE"
	default:
		return "HTTP_OR_TLS_FAILED"
	}
}

func tokenScope(ctx context.Context, b binding, token string) (string, error) {
	if !rfsToken.MatchString(token) {
		return "", errors.New("RFS_INVALID_TOKEN")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cl, closeTransport, e := managementClient(ctx, b)
	if e != nil {
		return "", errors.New("RFS_ADDRESS_UNAVAILABLE")
	}
	defer closeTransport()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort(b.Host, strconv.Itoa(b.Port))+"/api/v1/capabilities", nil)
	if e != nil {
		return "", errors.New("RFS_INVALID_TARGET")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	res, e := cl.Do(req)
	if e != nil {
		return "", errors.New(rfsTransportError(e))
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return "", errors.New("RFS_TOKEN_NOT_ACCEPTED")
	}
	if res.StatusCode != 200 {
		return "", errors.New("RFS_CAPABILITIES_UNAVAILABLE")
	}
	return decodeTokenScope(res.Body)
}

func decodeTokenScope(r io.Reader) (string, error) {
	raw, e := io.ReadAll(io.LimitReader(r, 8193))
	if e != nil || len(raw) > 8192 {
		return "", errors.New("RFS_CAPABILITIES_INVALID")
	}
	var caps struct {
		SchemaVersion int      `json:"schemaVersion"`
		ReadOnly      bool     `json:"readOnly"`
		Capabilities  []string `json:"capabilities"`
		TokenScope    string   `json:"tokenScope"`
	}
	if strictJSON(bytes.NewReader(raw), &caps) != nil || caps.SchemaVersion != 1 || !caps.ReadOnly || caps.Capabilities == nil {
		return "", errors.New("RFS_CAPABILITIES_INVALID")
	}
	switch caps.TokenScope {
	case "universal":
		return "universal", nil
	case "monitor", "":
		return "monitor", nil
	default:
		return "", errors.New("RFS_CAPABILITIES_INVALID")
	}
}

func (m *monitor) unifiedConfigured(b binding) bool {
	primary, e := m.credentials.load(b)
	if e != nil {
		return false
	}
	management, e := m.managementStore().load(b)
	return e == nil && primary == management
}

// The legacy API keeps its original save/remove operations. The unified form
// verifies the actual scope over pinned HTTPS before writing either vault.
func (m *monitor) bindUnified(b binding, token, scope string) error {
	if (scope != "universal" && scope != "monitor") || !rfsToken.MatchString(token) {
		return errCredential
	}
	old, oldErr := m.credentials.load(b)
	linked := m.unifiedConfigured(b)
	if e := m.credentials.save(b, token); e != nil {
		return e
	}
	rollback := func() {
		if oldErr == nil {
			_ = m.credentials.save(b, old)
		} else {
			_ = m.credentials.remove(b.ConnectionID)
		}
	}
	if scope == "universal" {
		if e := m.managementStore().save(b, token); e != nil {
			rollback()
			return e
		}
	} else if linked {
		// Replacing a linked universal token with a read-only token must not leave
		// the previous elevated credential silently bound. Independent legacy
		// management credentials, if any, are preserved.
		if e := m.managementStore().remove(b.ConnectionID); e != nil {
			rollback()
			return e
		}
	}
	return nil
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
	if strictJSON(http.MaxBytesReader(w, r.Body, 4096), &a) != nil || !rfsID.MatchString(a.ConnectionID) || a.Confirm != a.ConnectionID || (a.Action != "save" && a.Action != "remove" && a.Action != "save-unified" && a.Action != "verify") || ((a.Action == "remove" || a.Action == "verify") && a.Token != "") {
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
	if !ok && a.Action != "remove" {
		reply(w, r, 400, map[string]string{"error": "RFS_HTTPS_CONNECTION_REQUIRED"})
		return
	}
	if a.Action == "save-unified" || a.Action == "verify" {
		token := a.Token
		ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
		defer cancel()
		scope := ""
		var probeErr error
		if a.Action == "verify" {
			// Explicit migration: first test the already-bound legacy management
			// token. It is promoted only when the server verifies universal scope.
			if existing, err := m.managementStore().load(b); err == nil {
				candidate, err := tokenScope(ctx, b, existing)
				if err == nil && candidate == "universal" {
					token = existing
					scope = candidate
				}
			}
			if scope == "" {
				token, e = m.credentials.load(b)
				if e != nil {
					reply(w, r, 400, map[string]string{"error": "RFS_CREDENTIAL_REQUIRED"})
					return
				}
			}
		}
		if scope == "" {
			scope, probeErr = tokenScope(ctx, b, token)
		}
		if probeErr != nil {
			reply(w, r, 400, map[string]string{"error": probeErr.Error()})
			return
		}
		e = m.bindUnified(b, token, scope)
	} else if a.Action == "save" {
		e = m.credentials.save(b, a.Token)
	} else {
		if ok && m.unifiedConfigured(b) {
			e = m.managementStore().remove(a.ConnectionID)
		}
		if e == nil {
			e = m.credentials.remove(a.ConnectionID)
		}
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
		out.Error = rfsTransportError(e)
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

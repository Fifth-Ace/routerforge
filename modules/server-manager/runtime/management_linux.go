package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

// A separate encrypted store: monitor tokens never acquire management rights.
func (m *monitor) managementStore() credentialStore {
	return credentialStore{dir: m.credentials.dir + "-management"}
}
func managementBinding(s contract.State, id string) (binding, bool) {
	b, ok := connectionBinding(s, id)
	if !ok {
		return binding{}, false
	}
	p, e := project(s)
	if e != nil {
		return binding{}, false
	}
	for _, d := range p.Devices {
		if d.ID == b.DeviceID && d.Enabled {
			for _, c := range d.Connections {
				if c.ID == id && c.Enabled {
					return b, true
				}
			}
		}
	}
	return binding{}, false
}
func (m *monitor) managementConfigured(s contract.State, id string) bool {
	b, ok := managementBinding(s, id)
	if !ok {
		return false
	}
	_, e := m.managementStore().load(b)
	return e == nil
}
func (m *monitor) managementCredential(store catalogueReader, w http.ResponseWriter, r *http.Request) {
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
	b, ok := managementBinding(s, a.ConnectionID)
	if !ok && a.Action == "save" {
		reply(w, r, 400, map[string]string{"error": "RFS_HTTPS_CONNECTION_REQUIRED"})
		return
	}
	v := m.managementStore()
	if a.Action == "save" {
		e = v.save(b, a.Token)
	} else {
		e = v.remove(a.ConnectionID)
	}
	if e != nil {
		reply(w, r, 400, map[string]string{"error": "RFS_CREDENTIAL_UNAVAILABLE"})
		return
	}
	reply(w, r, 200, map[string]bool{"ok": true})
}

type managementRequest struct {
	ConnectionID string          `json:"connectionId"`
	ETag         string          `json:"etag"`
	Request      json.RawMessage `json:"request"`
}
type managementResult struct {
	OK        bool            `json:"ok"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	Uncertain bool            `json:"uncertain,omitempty"`
}

func managementError(code string, uncertain bool) managementResult {
	return managementResult{Error: code, Uncertain: uncertain}
}

// Resolve only the saved HTTPS endpoint, pin that DNS result and verify its TLS
// certificate. No redirects, proxies, arbitrary URL or browser-supplied token.
func managementCall(ctx context.Context, b binding, token string, raw []byte) managementResult {
	if !rfsToken.MatchString(token) || len(raw) == 0 || len(raw) > 32768 {
		return managementError("RFS_INVALID_REQUEST", false)
	}
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	cl, closeTransport, e := managementClient(ctx, b)
	if e != nil {
		return managementError("RFS_MANAGEMENT_ADDRESS_UNAVAILABLE", false)
	}
	defer closeTransport()
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+net.JoinHostPort(b.Host, strconv.Itoa(b.Port))+"/api/v1/manage/backup", bytes.NewReader(raw))
	if e != nil {
		return managementError("RFS_INVALID_TARGET", false)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, e := cl.Do(req)
	if e != nil {
		return managementError("RFS_MANAGEMENT_OUTCOME_UNKNOWN", true)
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return managementError("RFS_MANAGEMENT_AUTH_FAILED", false)
	}
	if res.StatusCode == 404 || res.StatusCode == 405 {
		return managementError("RFS_MANAGEMENT_UPDATE_REQUIRED", false)
	}
	body, e := io.ReadAll(io.LimitReader(res.Body, 512*1024+1))
	if e != nil || len(body) > 512*1024 {
		return managementError("RFS_MANAGEMENT_OUTCOME_UNKNOWN", true)
	}
	var out struct {
		OK     *bool           `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if strictJSON(bytes.NewReader(body), &out) != nil || out.OK == nil {
		return managementError("RFS_MANAGEMENT_OUTCOME_UNKNOWN", true)
	}
	if res.StatusCode == 200 && *out.OK && out.Result != nil && out.Error == "" {
		return managementResult{OK: true, Result: out.Result}
	}
	if !*out.OK && out.Result == nil && out.Error != "" {
		return managementError(out.Error, out.Error == "MANAGEMENT_OUTCOME_UNKNOWN" || out.Error != "MANAGEMENT_UNAVAILABLE" && res.StatusCode >= 500)
	}
	return managementError("RFS_MANAGEMENT_OUTCOME_UNKNOWN", true)
}
func (m *monitor) managementBackup(store catalogueReader, w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		reply(w, r, 403, map[string]string{"error": "RFS_ROOT_SESSION_REQUIRED"})
		return
	}
	var a managementRequest
	if strictJSON(http.MaxBytesReader(w, r.Body, 64<<10), &a) != nil || !rfsID.MatchString(a.ConnectionID) || len(a.Request) > 32768 {
		reply(w, r, 400, map[string]string{"error": "RFS_INVALID_REQUEST"})
		return
	}
	var action map[string]json.RawMessage
	var name string
	if json.Unmarshal(a.Request, &action) != nil || json.Unmarshal(action["action"], &name) != nil || name == "" {
		reply(w, r, 400, map[string]string{"error": "RFS_INVALID_REQUEST"})
		return
	}
	s, e := store.Get()
	if e != nil || s.Current.ETag != a.ETag {
		reply(w, r, 409, map[string]string{"error": "RFS_CATALOG_CHANGED"})
		return
	}
	b, ok := managementBinding(s, a.ConnectionID)
	if !ok {
		reply(w, r, 400, map[string]string{"error": "RFS_HTTPS_CONNECTION_REQUIRED"})
		return
	}
	token, e := m.managementStore().load(b)
	if e != nil {
		reply(w, r, 200, managementError("RFS_MANAGEMENT_TOKEN_REQUIRED", false))
		return
	}
	// The ordinary daemon write deadline is 10s; this one RPC may take 100s.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(110 * time.Second))
	if name == "migration-token" {
		reply(w, r, 200, m.migrationToken(s, b, token, a.Request, r))
		return
	}
	if strings.HasPrefix(name, "shared-storage-") {
		reply(w, r, 200, m.sharedAction(s, b, token, a.Request, name, r))
		return
	}
	result := managementCall(r.Context(), b, token, a.Request)
	if name == "profile-add" {
		result = m.cacheSharedCreated(s, b, a.Request, result)
	}
	reply(w, r, 200, result)
}

func managementClient(ctx context.Context, b binding) (*http.Client, func(), error) {
	ip, e := resolve(ctx, b.Host)
	if e != nil {
		return nil, nil, e
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(b.Port))
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10, TLSHandshakeTimeout: 10 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 8 * time.Second}).DialContext(c, "tcp", addr)
	}}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, tr.CloseIdleConnections, nil
}

var managementArchiveID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var managementArchiveStorage = regexp.MustCompile(`^(server|nas:[A-Za-z0-9][A-Za-z0-9_-]{0,47})$`)
var managementArchiveKey = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

func (m *monitor) managementArchive(store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(status int, code string) { reply(w, r, status, managementError(code, false)) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "RFS_ROOT_SESSION_REQUIRED")
		return
	}
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || len(q) != 2 || len(q["connectionId"]) != 1 || len(q["etag"]) != 1 || !rfsID.MatchString(q.Get("connectionId")) {
		fail(400, "RFS_INVALID_REQUEST")
		return
	}
	s, e := store.Get()
	if e != nil || s.Current.ETag != q.Get("etag") {
		fail(409, "RFS_CATALOG_CHANGED")
		return
	}
	b, ok := managementBinding(s, q.Get("connectionId"))
	if !ok {
		fail(400, "RFS_HTTPS_CONNECTION_REQUIRED")
		return
	}
	token, e := m.managementStore().load(b)
	if e != nil {
		fail(403, "RFS_MANAGEMENT_TOKEN_REQUIRED")
		return
	}
	upload := r.URL.EscapedPath() == "/v1/management-import"
	var body io.Reader
	var length int64
	var ident, storage, key, route, contentType string
	if upload {
		if r.ContentLength <= 0 || r.ContentLength > 1<<53-1 || len(r.TransferEncoding) != 0 || r.Header.Get("Content-Type") != "application/octet-stream" || r.Header.Get("Content-Encoding") != "" || len(r.Header.Values("X-RFS-RFF-Storage")) != 1 || len(r.Header.Values("X-RFS-RFF-Key")) > 1 {
			fail(400, "RFF_STREAM_REQUEST_INVALID")
			return
		}
		storage = r.Header.Get("X-RFS-RFF-Storage")
		key = r.Header.Get("X-RFS-RFF-Key")
		if !managementArchiveStorage.MatchString(storage) || key != "" && !managementArchiveKey.MatchString(key) {
			fail(400, "RFF_STREAM_REQUEST_INVALID")
			return
		}
		body = r.Body
		length = r.ContentLength
		route = "/import"
		contentType = "application/octet-stream"
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil || len(r.PostForm) != 2 || len(r.PostForm["id"]) != 1 || len(r.PostForm["storage"]) != 1 {
			fail(400, "RFF_STREAM_REQUEST_INVALID")
			return
		}
		ident = r.PostForm.Get("id")
		storage = r.PostForm.Get("storage")
		if !managementArchiveID.MatchString(ident) || !managementArchiveStorage.MatchString(storage) {
			fail(400, "RFF_STREAM_REQUEST_INVALID")
			return
		}
		data, _ := json.Marshal(map[string]string{"id": ident, "storage": storage})
		body = bytes.NewReader(data)
		length = int64(len(data))
		route = "/download"
		contentType = "application/json"
	}
	// Clear only the stream's total deadlines. The client context still cancels
	// the outbound request; Core revalidates the external root session.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	if upload {
		_ = rc.SetReadDeadline(time.Time{})
	}
	w.Header().Set("Connection", "close")
	cl, closeTransport, e := managementClient(r.Context(), b)
	if e != nil {
		fail(502, "RFS_MANAGEMENT_ADDRESS_UNAVAILABLE")
		return
	}
	defer closeTransport()
	req, e := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://"+net.JoinHostPort(b.Host, strconv.Itoa(b.Port))+"/api/v1/manage/backup"+route, body)
	if e != nil {
		fail(400, "RFS_INVALID_TARGET")
		return
	}
	req.ContentLength = length
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	if upload {
		req.Header.Set("X-RFS-RFF-Storage", storage)
		if key != "" {
			req.Header.Set("X-RFS-RFF-Key", key)
		}
	}
	res, e := cl.Do(req)
	if e != nil {
		fail(502, "RFS_MANAGEMENT_OUTCOME_UNKNOWN")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || upload {
		if res.StatusCode == 401 || res.StatusCode == 403 {
			fail(403, "RFS_MANAGEMENT_AUTH_FAILED")
			return
		}
		raw, e := io.ReadAll(io.LimitReader(res.Body, 4097))
		var out managementResult
		if e != nil || len(raw) > 4096 || json.Unmarshal(raw, &out) != nil {
			fail(502, "RFS_MANAGEMENT_OUTCOME_UNKNOWN")
			return
		}
		if res.StatusCode == 200 && upload && out.OK && out.Result != nil {
			reply(w, r, 200, out)
			return
		}
		if out.Error == "" || len(out.Error) > 128 || strings.ContainsAny(out.Error, "\r\n") {
			fail(502, "RFS_MANAGEMENT_OUTCOME_UNKNOWN")
			return
		}
		out.OK = false
		out.Result = nil
		out.Uncertain = res.StatusCode >= 500
		reply(w, r, 200, out)
		return
	}
	if res.ContentLength <= 0 || res.ContentLength > 1<<53-1 || res.Header.Get("Content-Type") != "application/octet-stream" {
		fail(502, "RFF_STREAM_RESPONSE_INVALID")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="server-`+ident+`.rff"`)
	w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	if _, e = io.CopyN(w, res.Body, res.ContentLength); e != nil {
		panic(http.ErrAbortHandler)
	}
}

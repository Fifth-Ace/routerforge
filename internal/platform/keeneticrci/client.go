// Package keeneticrci provides the local KeeneticOS RCI transport. It does not
// grant access to native commands, change configuration or retry mutations.
package keeneticrci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const BaseURL = "http://127.0.0.1:79/rci"
const Header = "X-NDMA-TKN"
const StateRelative = "var/lib/routerforge/keenetic-auth"

var ErrAuthorization = errors.New("RCI authorization rejected: check KeeneticOS access token in RouterForge settings")
var ErrCredential = errors.New("RCI credential unreadable: check KeeneticOS integration settings")

// Only the exact native loopback origin can receive the stored token. Other
// origins (including test servers used by existing clients) never load it.
func nativeRequest(r *http.Request) bool {
	return r.URL.Scheme == "http" && r.URL.Host == "127.0.0.1:79" && r.URL.User == nil &&
		(r.URL.Path == "/rci" || strings.HasPrefix(r.URL.Path, "/rci/"))
}

type transport struct {
	base http.RoundTripper
	load func() (Credential, error)
}

func (t transport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !nativeRequest(req) {
		return t.base.RoundTrip(req)
	}
	c, err := t.load()
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, ErrCredential
	}
	r := req.Clone(req.Context())
	r.Header.Del(Header)
	if c.Token != "" {
		r.Header.Set(Header, c.Token)
	}
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, ErrAuthorization
	}
	return resp, nil
}

func newHTTPClient(timeout time.Duration, load func() (Credential, error)) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: transport{base: &http.Transport{
			Proxy:       nil,
			DialContext: (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		}, load: load},
		// RCI does not require redirects. Never forward a credential to a
		// different path, origin, or scheme; never replay a mutating request.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// NewClient is shared by the existing DNS and NFQWS clients. Credential reload
// per request allows changing the token without restarting the modules.
func NewClient(timeout time.Duration) *http.Client {
	return newHTTPClient(timeout, DefaultStore().Load)
}

// NewRequiredClient is used by external integrations: missing credentials must
// not silently become anonymous requests even during a concurrent detach.
func NewRequiredClient(timeout time.Duration) *http.Client {
	return newHTTPClient(timeout, func() (Credential, error) {
		c, err := DefaultStore().Load()
		if err != nil || c.Token == "" {
			return Credential{}, ErrCredential
		}
		return c, nil
	})
}

// RequestJSON is the shared authenticated RCI transport for bounded native
// integrations. Mutations are sent only to the loopback RCI origin and never
// follow redirects; callers remain responsible for an allow-listed command.
func RequestJSON(ctx context.Context, method, path string, payload any) (any, error) {
	if path == "" || !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsAny(path, "\r\n") {
		return nil, errors.New("invalid RCI path")
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := NewRequiredClient(8 * time.Second)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, errors.New("RCI response unavailable")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("RCI HTTP %d", resp.StatusCode)
	}
	var out any
	if json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("RCI invalid JSON")
	}
	if hasApplicationError(out) {
		return nil, errors.New("RCI application error")
	}
	return out, nil
}

type ProbeResult struct {
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
}

// Probe is read-only. A 200 on firmware that still permits anonymous loopback
// is not proof of enforcement; the result describes the observed response.
func Probe(ctx context.Context, c Credential) ProbeResult {
	client := newHTTPClient(5*time.Second, func() (Credential, error) { return c, nil })
	defer client.CloseIdleConnections()
	return probeWithClient(ctx, client)
}

func probeWithClient(ctx context.Context, client *http.Client) ProbeResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+"/show/version", nil)
	if err != nil {
		return ProbeResult{State: "unavailable"}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if errors.Is(err, ErrAuthorization) {
		return ProbeResult{State: "authorization_required"}
	}
	if err != nil {
		return ProbeResult{State: "unavailable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return ProbeResult{State: "authorization_required"}
	}
	if resp.StatusCode != 200 {
		return ProbeResult{State: "unavailable"}
	}
	var v map[string]any
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &v) != nil || hasApplicationError(v) {
		return ProbeResult{State: "invalid_response"}
	}
	version, _ := v["release"].(string)
	title, _ := v["title"].(string)
	if version == "" && title == "" {
		return ProbeResult{State: "invalid_response"}
	}
	if title == "" {
		title = version
	}
	// Never surface arbitrary fields, even from a malformed RCI response.
	if len(title) > 64 || strings.ContainsAny(title, "\r\n\x00") {
		return ProbeResult{State: "invalid_response"}
	}
	return ProbeResult{State: "reachable", Version: title}
}

func hasApplicationError(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x["status"].(string); ok && strings.EqualFold(strings.TrimSpace(s), "error") {
			return true
		}
		for _, child := range x {
			if hasApplicationError(child) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if hasApplicationError(child) {
				return true
			}
		}
	}
	return false
}

func checkProbe(p ProbeResult) error {
	if p.State != "reachable" {
		return fmt.Errorf("RCI probe: %s", p.State)
	}
	return nil
}

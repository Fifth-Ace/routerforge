package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const gatewayPrefix = "/api/native-gateway/v1/"
const gatewaySettings = "/api/settings/native-gateway"

var gatewayRoutes = map[string]string{gatewayPrefix + "interfaces": "interfaces.read", gatewayPrefix + "policies": "policies.read", gatewayPrefix + "dns/resolvers": "dns.resolvers.read", gatewayPrefix + "mesh": "mesh.read"}
var gatewayUnsupported = errors.New("unsupported_native_response")
var gatewayUnavailable = errors.New("native_unavailable")

type nativeGateway struct {
	registry *keeneticrci.GatewayRegistry
	read     func(context.Context, string) (any, error)
	slots    chan struct{}
}

func newNativeGateway() *nativeGateway {
	return &nativeGateway{registry: &keeneticrci.GatewayRegistry{Dir: filepath.Join("/opt", keeneticrci.GatewayStateRelative)}, read: gatewayNativeRead, slots: make(chan struct{}, 4)}
}
func gatewayError(w http.ResponseWriter, status int, code string) {
	writeAuthJSON(w, status, map[string]string{"error": code})
}
func gatewayAudit(id, cap, action, result string) {
	log.Printf("native_gateway integration=%q capability=%q action=%q result=%q", id, cap, action, result)
}
func (g *nativeGateway) dispatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Intercept the reserved namespace before ServeMux can normalize a path.
		if cap, ok := gatewayRoutes[r.URL.Path]; ok {
			g.data(w, r, cap)
			return
		}
		if r.URL.Path == gatewayPrefix+"mesh/action" {
			g.control(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/native-gateway/") {
			gatewayError(w, 404, "unknown_route")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (g *nativeGateway) control(w http.ResponseWriter, r *http.Request) {
	if r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Method != http.MethodPost || r.ContentLength < 0 || len(r.TransferEncoding) != 0 {
		gatewayError(w, 400, "invalid_request")
		return
	}
	if !gatewayLocal(r) && !gatewayRemote(r) {
		gatewayError(w, 403, "local_access_required")
		return
	}
	a := r.Header.Values("Authorization")
	if len(a) > 1 || (len(a) == 1 && !strings.HasPrefix(a[0], "Bearer ")) {
		gatewayError(w, 401, "invalid_identity")
		return
	}
	token := ""
	if len(a) == 1 {
		token = strings.TrimPrefix(a[0], "Bearer ")
	}
	id, allowed, e := g.registry.Authorize(token, "mesh.control")
	if e != nil {
		gatewayError(w, 503, "registry_unavailable")
		return
	}
	if id == "" {
		gatewayError(w, 401, "invalid_identity")
		return
	}
	if !allowed {
		gatewayAudit(id, "mesh.control", "control", "denied")
		gatewayError(w, 403, "missing_grant")
		return
	}
	var body struct {
		Operation     string `json:"operation"`
		AccessPointID string `json:"access_point_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.AccessPointID == "" {
		gatewayError(w, 400, "invalid_request")
		return
	}
	result, e := nativeMeshAction(r.Context(), body.Operation, body.AccessPointID)
	if e != nil || rciResultAccepted(result) != nil {
		gatewayAudit(id, "mesh.control", "control", "failed")
		gatewayError(w, 502, "native_control_failed")
		return
	}
	gatewayAudit(id, "mesh.control", "control", "ok")
	writeAuthJSON(w, 200, map[string]any{"api_version": 1, "capability": "mesh.control", "operation": body.Operation, "result": result})
}
func gatewayLocal(r *http.Request) bool {
	peer, _, e := net.SplitHostPort(r.RemoteAddr)
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if e != nil || peer != "127.0.0.1" || !ok || local == nil || local.IP.String() != "127.0.0.1" || r.Host != net.JoinHostPort("127.0.0.1", strconv.Itoa(local.Port)) || routerForgeForwarded(r) {
		return false
	}
	for k := range r.Header {
		if strings.EqualFold(k, "Origin") || strings.EqualFold(k, "Cookie") || strings.HasPrefix(strings.ToLower(k), "sec-fetch-") {
			return false
		}
	}
	return true
}

// Remote Core integrations use the same grant registry over HTTPS. Browser
// and forwarded requests remain excluded; the bearer grant is the authority.
func gatewayRemote(r *http.Request) bool {
	if r.TLS == nil || routerForgeForwarded(r) || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || len(r.Header.Values("Sec-Fetch-Site")) != 0 {
		return false
	}
	a := r.Header.Values("Authorization")
	return len(a) == 1 && strings.HasPrefix(a[0], "Bearer ") && len(strings.TrimPrefix(a[0], "Bearer ")) == 64
}
func (g *nativeGateway) data(w http.ResponseWriter, r *http.Request, cap string) {
	if r.URL.EscapedPath() != r.URL.Path || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		gatewayError(w, 400, "invalid_request")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		gatewayError(w, 405, "method_not_allowed")
		return
	}
	if !gatewayLocal(r) && !gatewayRemote(r) {
		gatewayError(w, 403, "local_access_required")
		return
	}
	a := r.Header.Values("Authorization")
	if len(a) > 1 || (len(a) == 1 && !strings.HasPrefix(a[0], "Bearer ")) {
		gatewayError(w, 401, "invalid_identity")
		return
	}
	token := ""
	if len(a) == 1 {
		token = strings.TrimPrefix(a[0], "Bearer ")
	}
	id, allowed, e := g.registry.Authorize(token, cap)
	if e != nil {
		gatewayError(w, 503, "registry_unavailable")
		return
	}
	if id == "" {
		gatewayError(w, 401, "invalid_identity")
		return
	}
	if !allowed {
		gatewayAudit(id, cap, "read", "denied")
		gatewayError(w, 403, "missing_grant")
		return
	}
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		gatewayError(w, 429, "busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	data, e := g.read(ctx, cap)
	if e != nil {
		code, reason := 502, "native_read_failed"
		if errors.Is(e, gatewayUnavailable) {
			code, reason = 503, "native_unavailable"
		} else if errors.Is(e, gatewayUnsupported) {
			code, reason = 503, "unsupported_native_response"
		}
		gatewayAudit(id, cap, "read", reason)
		gatewayError(w, code, reason)
		return
	}
	gatewayAudit(id, cap, "read", "ok")
	writeAuthJSON(w, 200, map[string]any{"api_version": 1, "capability": cap, "data": data})
}
func gatewayManagementOrigin(r *http.Request) bool {
	site := strings.ToLower(r.Header.Get("Sec-Fetch-Site"))
	if site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if len(r.Header.Values("Origin")) == 0 {
		return r.Method == http.MethodGet
	}
	origin, ok := routerForgeExactOrigin(r)
	return ok && (origin.Scheme == "https" || (origin.Scheme == "http" && r.TLS == nil && routerForgeTrustedLANOn(r)))
}

func (g *nativeGateway) management(auth *authManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if user, ok := auth.passwordSessionUser(r); !ok || user != "root" {
			gatewayError(w, 401, "root_session_required")
			return
		}
		if r.URL.EscapedPath() != gatewaySettings || r.URL.RawQuery != "" || r.URL.ForceQuery || !gatewayManagementOrigin(r) {
			gatewayError(w, 403, "invalid_origin_or_path")
			return
		}
		if r.Method == http.MethodGet {
			out, e := g.registry.List()
			if e != nil {
				gatewayError(w, 503, "registry_unavailable")
				return
			}
			writeAuthJSON(w, 200, out)
			return
		}
		if r.Method != http.MethodPost {
			methodNotAllowedJSON(w, "GET, POST")
			return
		}
		if _, ok := routerForgeExactOrigin(r); !ok {
			gatewayError(w, 403, "invalid_origin")
			return
		}
		if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			gatewayError(w, 415, "json_required")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var a keeneticrci.GatewayAction
		if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF {
			gatewayError(w, 400, "invalid_request")
			return
		}
		out, e := g.registry.Apply(a)
		if e != nil {
			code := 400
			if errors.Is(e, keeneticrci.ErrGatewayStore) {
				code = 503
			} else if errors.Is(e, keeneticrci.ErrGatewayConflict) {
				code = 409
			}
			gatewayError(w, code, e.Error())
			return
		}
		id := a.ID
		if a.Manifest != nil {
			id = a.Manifest.ID
		}
		gatewayAudit(id, "", a.Action, "ok")
		writeAuthJSON(w, 200, out)
	}
}

type gatewayInterface struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	State string `json:"state,omitempty"`
}

var gatewayNativeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,95}$`)

func gatewayText(s string) string {
	if len(s) > 128 || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	return s
}
func gatewayInterfaces(raw string) (any, error) {
	items := []gatewayInterface{}
	seen := map[string]bool{}
	var cur gatewayInterface
	flush := func() {
		if gatewayNativeID.MatchString(cur.ID) && !seen[cur.ID] {
			items = append(items, cur)
			seen[cur.ID] = true
		}
		cur = gatewayInterface{}
	}
	s := bufio.NewScanner(strings.NewReader(raw))
	for s.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(s.Text()), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "id":
			flush()
			cur.ID = v
		case "interface-name":
			cur.Name = gatewayText(v)
		case "state":
			switch strings.ToLower(v) {
			case "up", "down", "running", "stopped", "unknown":
				cur.State = strings.ToLower(v)
			}
		}
	}
	flush()
	if s.Err() != nil || len(items) == 0 {
		return nil, gatewayUnsupported
	}
	return map[string]any{"interfaces": items}, nil
}

type gatewayPolicy struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
}

var gatewayPolicyID = regexp.MustCompile(`^(System|Policy[0-9]+)$`)

func gatewayPolicies(v any) (any, error) {
	items := []gatewayPolicy{}
	seen := map[string]bool{}
	add := func(id string, entry map[string]any) bool {
		if !gatewayPolicyID.MatchString(id) || seen[id] {
			return false
		}
		name, _ := entry["description"].(string)
		if name == "" {
			name, _ = entry["name"].(string)
		}
		items = append(items, gatewayPolicy{id, gatewayText(name)})
		seen[id] = true
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		if rows, ok := x["policy"].([]any); ok {
			for _, row := range rows {
				m, ok := row.(map[string]any)
				if !ok {
					return nil, gatewayUnsupported
				}
				i, ok := m["index"].(float64)
				if !ok || i < 0 || i > 65535 || i != float64(int(i)) || !add(fmt.Sprintf("Policy%d", int(i)), m) {
					return nil, gatewayUnsupported
				}
			}
		} else {
			if len(x) == 0 {
				return nil, gatewayUnsupported
			}
			for id, row := range x {
				m, ok := row.(map[string]any)
				if !ok || !add(id, m) {
					return nil, gatewayUnsupported
				}
			}
		}
	default:
		return nil, gatewayUnsupported
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return map[string]any{"policies": items}, nil
}
func gatewayRCI(ctx context.Context, client *http.Client, path string) (any, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, keeneticrci.BaseURL+path, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Accept", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return nil, gatewayUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 400 {
		return nil, gatewayUnsupported
	}
	if resp.StatusCode != 200 {
		return nil, gatewayUnavailable
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	var v any
	if e != nil || len(b) > 1<<20 || json.Unmarshal(b, &v) != nil {
		return nil, gatewayUnsupported
	}
	// Some KeeneticOS builds return a native status instead of the optional active DNS inventory.
	// Preserve that recognized response so configured counts can still be returned.
	if gatewayNativeError(v) && !(path == "/show/ip/name-server" && gatewayStatusOnly(v)) {
		return nil, gatewayUnsupported
	}
	return v, nil
}
func gatewayStatusOnly(v any) bool {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return false
	}
	rows, ok := m["status"].([]any)
	if !ok || len(rows) == 0 {
		return false
	}
	for _, row := range rows {
		entry, ok := row.(map[string]any)
		if !ok {
			return false
		}
		status, ok := entry["status"].(string)
		if !ok || strings.TrimSpace(status) == "" {
			return false
		}
	}
	return true
}
func gatewayNativeError(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x["status"].(string); ok && strings.EqualFold(s, "error") {
			return true
		}
		for _, c := range x {
			if gatewayNativeError(c) {
				return true
			}
		}
	case []any:
		for _, c := range x {
			if gatewayNativeError(c) {
				return true
			}
		}
	}
	return false
}
func gatewayCount(v any) (int, error) {
	if v == nil {
		return 0, nil
	}
	rows, ok := v.([]any)
	if !ok {
		return 0, gatewayUnsupported
	}
	for _, r := range rows {
		if _, ok := r.(map[string]any); !ok {
			return 0, gatewayUnsupported
		}
	}
	return len(rows), nil
}
func gatewayDNS(proxy, saved, active any) (any, error) {
	p, ok := proxy.(map[string]any)
	if !ok {
		return nil, gatewayUnsupported
	}
	counts := map[string]int{}
	for k, protocol := range map[string]string{"tls": "DoT", "https": "DoH"} {
		if v, exists := p[k]; exists {
			m, ok := v.(map[string]any)
			if !ok {
				return nil, gatewayUnsupported
			}
			n, e := gatewayCount(m["upstream"])
			if e != nil {
				return nil, e
			}
			counts[protocol] = n
		} else {
			counts[protocol] = 0
		}
	}
	if len(p) > 0 {
		_, tls := p["tls"]
		_, https := p["https"]
		if !tls && !https {
			return nil, gatewayUnsupported
		}
	}
	if m, ok := saved.(map[string]any); ok {
		var exists bool
		saved, exists = m["server"]
		if !exists {
			return nil, gatewayUnsupported
		}
	}
	n, e := gatewayCount(saved)
	if e != nil {
		return nil, e
	}
	counts["DNS"] = n
	if gatewayStatusOnly(active) {
		return map[string]any{"configured_counts": counts, "active_count": nil, "available": true}, nil
	}
	m, ok := active.(map[string]any)
	if !ok {
		return nil, gatewayUnsupported
	}
	rows, ok := m["server"]
	if !ok {
		return nil, gatewayUnsupported
	}
	n, e = gatewayCount(rows)
	if e != nil {
		return nil, e
	}
	return map[string]any{"configured_counts": counts, "active_count": n, "available": true}, nil
}

type gatewayOutput struct{ bytes.Buffer }

func (w *gatewayOutput) Write(p []byte) (int, error) {
	if len(p) > (1<<20)-w.Len() {
		return 0, gatewayUnsupported
	}
	return w.Buffer.Write(p)
}
func gatewayReadInterfaces(ctx context.Context) (any, error) {
	cmd, e := safety.CommandContext(ctx, "/bin/ndmc", "-c", "show interface")
	if e != nil {
		return nil, gatewayUnavailable
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(key, "LD_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH=/lib:/usr/lib")
	var output gatewayOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	if e = cmd.Run(); e != nil {
		return nil, gatewayUnavailable
	}
	return gatewayInterfaces(output.String())
}
func gatewayNativeRead(ctx context.Context, cap string) (any, error) {
	if cap == "interfaces.read" {
		return gatewayReadInterfaces(ctx)
	}
	if cap == "mesh.read" {
		aps, metrics, err := nativeMeshSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"access_points": aps, "metrics": metrics}, nil
	}
	c := keeneticrci.NewRequiredClient(5 * time.Second)
	defer c.CloseIdleConnections()
	switch cap {
	case "policies.read":
		v, e := gatewayRCI(ctx, c, "/show/ip/policy")
		if e != nil {
			return nil, e
		}
		return gatewayPolicies(v)
	case "dns.resolvers.read":
		p, e := gatewayRCI(ctx, c, "/show/sc/dns-proxy")
		if e != nil {
			return nil, e
		}
		s, e := gatewayRCI(ctx, c, "/show/sc/ip/name-server")
		if e != nil {
			return nil, e
		}
		a, e := gatewayRCI(ctx, c, "/show/ip/name-server")
		if e != nil {
			return nil, e
		}
		return gatewayDNS(p, s, a)
	}
	return nil, gatewayUnsupported
}

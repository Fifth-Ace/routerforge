package main

import (
	"context"
	"encoding/json"
	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeGatewayHTTP(t *testing.T) {
	g := newNativeGateway()
	g.registry.Dir = filepath.Join(t.TempDir(), "registry")
	calls := 0
	g.read = func(context.Context, string) (any, error) {
		calls++
		return map[string]any{"interfaces": []string{"Bridge0"}}, nil
	}
	m := keeneticrci.GatewayManifest{ID: "org.example.reader", Name: "Reader", Version: 1, Capabilities: []string{"interfaces.read"}}
	if _, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "register", Manifest: &m}); e != nil {
		t.Fatal(e)
	}
	out, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "grant", ID: m.ID, Grants: m.Capabilities})
	if e != nil {
		t.Fatal(e)
	}
	h := g.dispatch(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(418) }))
	for _, tc := range []struct {
		name, path, method, peer, token string
		header                          string
		want                            int
	}{{"ok", "interfaces", "GET", "127.0.0.1:1234", out.Token, "", 200}, {"missing", "interfaces", "GET", "127.0.0.1:1234", "", "", 401}, {"wrong grant", "policies", "GET", "127.0.0.1:1234", out.Token, "", 403}, {"remote", "interfaces", "GET", "192.168.1.8:1234", out.Token, "", 403}, {"forwarded", "interfaces", "GET", "127.0.0.1:1234", out.Token, "X-Forwarded-For", 403}, {"browser", "interfaces", "GET", "127.0.0.1:1234", out.Token, "Origin", 403}, {"encoded", "%69nterfaces", "GET", "127.0.0.1:1234", out.Token, "", 400}, {"write", "interfaces", "POST", "127.0.0.1:1234", out.Token, "", 405}, {"unknown", "other", "GET", "127.0.0.1:1234", out.Token, "", 404}} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "http://127.0.0.1:2233"+gatewayPrefix+tc.path, nil)
			r.RemoteAddr = tc.peer
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2233}))
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			if tc.header != "" {
				r.Header.Set(tc.header, "test")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
	if calls != 1 {
		t.Fatalf("native calls %d", calls)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:2233/api/health", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 418 {
		t.Fatal("ordinary handler changed")
	}
}
func TestNativeGatewayRequiresPasswordSessionOnLAN(t *testing.T) {
	a := newAuthManager()
	g := newNativeGateway()
	g.registry.Dir = filepath.Join(t.TempDir(), "registry")
	r := httptest.NewRequest("GET", "http://192.168.1.1:2233"+gatewaySettings, nil)
	r.RemoteAddr = "192.168.1.2:1111"
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.168.1.1"), Port: 2233}))
	if !routerForgeTrustedLAN(r) {
		t.Fatal("not a trusted LAN fixture")
	}
	w := httptest.NewRecorder()
	g.management(a)(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	login := httptest.NewRecorder()
	if e := a.createSession(login, "root"); e != nil {
		t.Fatal(e)
	}
	r.AddCookie(login.Result().Cookies()[0])
	w = httptest.NewRecorder()
	g.management(a)(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestNativeGatewayProjections(t *testing.T) {
	decode := func(s string) any {
		var v any
		if e := json.Unmarshal([]byte(s), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	p, e := gatewayPolicies(decode(`{"Policy0":{"description":"main","secret":"private"}}`))
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "private") || !strings.Contains(string(b), "Policy0") {
		t.Fatal(string(b))
	}
	if _, e = gatewayPolicies(decode(`{"unknown":{}}`)); e == nil {
		t.Fatal("unknown accepted")
	}
	d, e := gatewayDNS(decode(`{"tls":{"upstream":[{"address":"secret"}]}}`), decode(`[]`), decode(`{"server":[]}`))
	if e != nil {
		t.Fatal(e)
	}
	b, _ = json.Marshal(d)
	if strings.Contains(string(b), "secret") || !strings.Contains(string(b), `"DoT":1`) {
		t.Fatal(string(b))
	}
	if _, e = gatewayInterfaces("id: Bridge0\ninterface-name: Home\nstate: up\naddress: 192.168.1.1"); e != nil {
		t.Fatal(e)
	}
}

func TestNativeGatewayRealHTTP(t *testing.T) {
	g := newNativeGateway()
	g.registry.Dir = filepath.Join(t.TempDir(), "registry")
	g.read = func(context.Context, string) (any, error) { return map[string]int{"count": 1}, nil }
	m := keeneticrci.GatewayManifest{ID: "reader", Name: "Reader", Version: 1, Capabilities: []string{"interfaces.read"}}
	if _, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "register", Manifest: &m}); e != nil {
		t.Fatal(e)
	}
	out, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "grant", ID: m.ID, Grants: m.Capabilities})
	if e != nil {
		t.Fatal(e)
	}
	s := httptest.NewServer(g.dispatch(http.NotFoundHandler()))
	defer s.Close()
	for _, tc := range []struct {
		duplicate bool
		want      int
	}{{false, 200}, {true, 401}} {
		r, e := http.NewRequest("GET", s.URL+gatewayPrefix+"interfaces", nil)
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Add("Authorization", "Bearer "+out.Token)
		if tc.duplicate {
			r.Header.Add("Authorization", "Bearer "+out.Token)
		}
		response, e := s.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		response.Body.Close()
		if response.StatusCode != tc.want {
			t.Fatal(response.StatusCode, tc.want)
		}
	}
	if _, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "revoke", ID: m.ID}); e != nil {
		t.Fatal(e)
	}
	r, _ := http.NewRequest("GET", s.URL+gatewayPrefix+"interfaces", nil)
	r.Header.Set("Authorization", "Bearer "+out.Token)
	res, e := s.Client().Do(r)
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal(res.StatusCode)
	}
}

func TestNativeGatewayRemoteBearerGrant(t *testing.T) {
	g := newNativeGateway()
	g.registry.Dir = filepath.Join(t.TempDir(), "registry")
	g.read = func(context.Context, string) (any, error) { return map[string]any{"reachable": true}, nil }
	m := keeneticrci.GatewayManifest{ID: "remote", Name: "Remote", Version: 1, Capabilities: []string{"interfaces.read"}}
	if _, err := g.registry.Apply(keeneticrci.GatewayAction{Action: "register", Manifest: &m}); err != nil {
		t.Fatal(err)
	}
	grant, err := g.registry.Apply(keeneticrci.GatewayAction{Action: "grant", ID: m.ID, Grants: m.Capabilities})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(g.dispatch(http.NotFoundHandler()))
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL+gatewayPrefix+"interfaces", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+grant.Token)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("remote status=%d", res.StatusCode)
	}
}

func TestNativeGatewayAllCapabilities(t *testing.T) {
	g := newNativeGateway()
	g.registry.Dir = filepath.Join(t.TempDir(), "registry")
	g.read = func(_ context.Context, cap string) (any, error) {
		return map[string]string{"capability_seen": cap}, nil
	}
	manifest := keeneticrci.GatewayManifest{ID: "reader.all", Name: "All reads", Version: 1, Capabilities: []string{"interfaces.read", "policies.read", "dns.resolvers.read"}}
	if _, err := g.registry.Apply(keeneticrci.GatewayAction{Action: "register", Manifest: &manifest}); err != nil {
		t.Fatal(err)
	}
	grant, err := g.registry.Apply(keeneticrci.GatewayAction{Action: "grant", ID: manifest.ID, Grants: manifest.Capabilities})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(g.dispatch(http.NotFoundHandler()))
	defer server.Close()
	for _, tc := range []struct{ path, capability string }{
		{"interfaces", "interfaces.read"}, {"policies", "policies.read"}, {"dns/resolvers", "dns.resolvers.read"},
	} {
		t.Run(tc.capability, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, server.URL+gatewayPrefix+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+grant.Token)
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var body struct {
				Version    int               `json:"api_version"`
				Capability string            `json:"capability"`
				Data       map[string]string `json:"data"`
			}
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 200 || body.Version != 1 || body.Capability != tc.capability || body.Data["capability_seen"] != tc.capability {
				t.Fatalf("status=%d response=%+v", res.StatusCode, body)
			}
		})
	}
}

func TestNativeGatewayOpenAccessHTTP(t *testing.T) {
	g := newNativeGateway()
	g.registry.Dir = filepath.Join(t.TempDir(), "registry")
	g.read = func(_ context.Context, cap string) (any, error) { return map[string]string{"cap": cap}, nil }
	h := g.dispatch(http.NotFoundHandler())
	server := httptest.NewServer(h)
	defer server.Close()
	check := func(method, path, header string, want int) {
		t.Helper()
		r, e := http.NewRequest(method, server.URL+gatewayPrefix+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		if header != "" {
			r.Header.Set(header, "test")
		}
		res, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d want %d", method, path, res.StatusCode, want)
		}
	}
	check("GET", "interfaces", "", 401)
	if _, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "enable_open_access"}); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"interfaces", "policies", "dns/resolvers"} {
		check("GET", p, "", 200)
	}
	check("POST", "interfaces", "", 405)
	check("GET", "interfaces", "Origin", 403)
	check("GET", "interfaces", "X-Forwarded-For", 403)
	r := httptest.NewRequest("GET", "http://127.0.0.1:2233"+gatewayPrefix+"interfaces", nil)
	r.RemoteAddr = "192.168.1.2:1111"
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2233}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	if _, e := g.registry.Apply(keeneticrci.GatewayAction{Action: "disable_open_access"}); e != nil {
		t.Fatal(e)
	}
	check("GET", "interfaces", "", 401)
}

// KeeneticOS 5.2.1: configured TLS upstreams are readable even when
// the active-name-server command responds with a native status only.
func TestNativeGatewayDNSStatusOnly(t *testing.T) {
	decode := func(raw string) any {
		t.Helper()
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	proxy := decode(`{"rebind-protect":{"auto":true},"intercept":{"enable":true},"tls":{"upstream":[{"address":"a"},{"address":"b"},{"address":"c"},{"address":"d","domain":"example"},{"address":"e"},{"address":"f"}]}}`)
	saved := decode(`[]`)
	for _, status := range []string{"warning", "error"} {
		t.Run(status, func(t *testing.T) {
			raw := `{"status":[{"status":"` + status + `","code":"test","ident":"test","warning":"test","message":"private"}]}`
			client := &http.Client{Transport: gatewayDNSFixtureTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw)), Header: make(http.Header)}, nil
			})}
			active, err := gatewayRCI(context.Background(), client, "/show/ip/name-server")
			if err != nil {
				t.Fatal(err)
			}
			data, err := gatewayDNS(proxy, saved, active)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(data)
			want := `{"active_count":null,"available":true,"configured_counts":{"DNS":0,"DoH":0,"DoT":6}}`
			if string(got) != want {
				t.Fatalf("got %s want %s", got, want)
			}
			if status == "error" {
				if _, err := gatewayRCI(context.Background(), client, "/show/sc/dns-proxy"); err == nil {
					t.Fatal("required source error accepted")
				}
			}
		})
	}
	for _, raw := range []string{`{"status":[]}`, `{"status":[{}]}`, `{"unrecognized":true}`} {
		if _, err := gatewayDNS(proxy, saved, decode(raw)); err == nil {
			t.Fatalf("unexpected success: %s", raw)
		}
	}
	data, err := gatewayDNS(proxy, saved, decode(`{"server":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(data)
	if !strings.Contains(string(got), `"active_count":0`) {
		t.Fatal(string(got))
	}
}

type gatewayDNSFixtureTransport func(*http.Request) (*http.Response, error)

func (f gatewayDNSFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A real active inventory still produces an integer count; no native addresses
// or resolver credentials are exposed by the projection.
func TestNativeGatewayDNSActiveProjection(t *testing.T) {
	var proxy, saved, active any
	for _, fixture := range []struct {
		raw  string
		dest *any
	}{
		{`{"tls":{"upstream":[{"address":"private-dot"}]},"https":{"upstream":[{"address":"private-doh"}]}}`, &proxy},
		{`[{"address":"private-plain"}]`, &saved},
		{`{"server":[{"address":"private-active"},{"address":"private-other"}]}`, &active},
	} {
		if err := json.Unmarshal([]byte(fixture.raw), fixture.dest); err != nil {
			t.Fatal(err)
		}
	}
	data, err := gatewayDNS(proxy, saved, active)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"active_count":2,"available":true,"configured_counts":{"DNS":1,"DoH":1,"DoT":1}}`
	if string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

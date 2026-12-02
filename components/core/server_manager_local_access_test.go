package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestW45CLocalHTTPTransport(t *testing.T) {
	for _, tc := range []struct {
		name, host, local, peer, header, origin string
		want                                    bool
	}{
		{"lan", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "", "", true},
		{"ula", "[fd12:3456::1]:2233", "[fd12:3456::1]:2233", "[fd12:3456::2]:50000", "", "", true},
		{"domain", "router.home:2233", "192.168.10.1:2233", "192.168.10.42:50000", "", "", false},
		{"public-peer", "192.168.10.1:2233", "192.168.10.1:2233", "8.8.8.8:50000", "", "", false},
		{"routed-private-lan", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.1.42:50000", "", "", true},
		{"other-private-listener", "192.168.1.252:2233", "192.168.1.252:2233", "192.168.1.42:50000", "", "", true},
		{"literal-loopback", "127.0.0.1:2233", "127.0.0.1:2233", "127.0.0.1:50000", "", "", false},
		{"wrong-listener", "192.168.10.1:2233", "192.168.11.1:2233", "192.168.10.42:50000", "", "", false},
		{"wrong-port", "192.168.10.1:80", "192.168.10.1:2233", "192.168.10.42:50000", "", "", false},
		{"loopback-proxy", "192.168.10.1:2233", "192.168.10.1:2233", "127.0.0.1:50000", "", "", false},
		{"self-proxy", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.1:50000", "", "", false},
		{"forwarded", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "X-Forwarded-For", "", false},
		{"forwarded-standard", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "Forwarded", "", false},
		{"forwarded-realip", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "X-Real-IP", "", false},
		{"public-host", "8.8.8.8:2233", "8.8.8.8:2233", "192.168.10.42:50000", "", "", false},
		{"cross-origin", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "", "http://attacker.example", false},
		{"origin-path", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "", "http://192.168.10.1:2233/path", false},
		{"origin-duplicate", "192.168.10.1:2233", "192.168.10.1:2233", "192.168.10.42:50000", "Origin", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "http://"+tc.host+"/api/modules/server-manager/ssh-credential", nil)
			local, e := net.ResolveTCPAddr("tcp", tc.local)
			if e != nil {
				t.Fatal(e)
			}
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local))
			r.RemoteAddr = tc.peer
			origin := tc.origin
			if origin == "" {
				origin = "http://" + tc.host
			}
			r.Header.Set("Origin", origin)
			if tc.header != "" {
				r.Header.Add(tc.header, "192.168.10.42")
			}
			got := serverManagerProtectedOrigin(r, func(r *http.Request) bool { return serverManagerLocalHTTPOn(r) })
			if got != tc.want {
				t.Fatalf("allowed=%v want=%v", got, tc.want)
			}
		})
	}
	r := httptest.NewRequest(http.MethodPost, "http://192.168.10.1:2233/x", nil)
	if serverManagerLocalHTTPOn(r) {
		t.Fatal("missing listener accepted")
	}
	r.Header.Set("Origin", "https://192.168.10.1:2233")
	if !serverManagerProtectedOrigin(r, func(*http.Request) bool { return false }) {
		t.Fatal("HTTPS regression")
	}
}

func TestW45CLocalHTTPRootAndRoutes(t *testing.T) {
	auth := &authManager{config: securityConfig{AuthRequired: true}, sessions: map[string]authSession{"root-fixture": {User: "root", ExpiresAt: time.Now().Add(time.Hour)}, "user-fixture": {User: "user", ExpiresAt: time.Now().Add(time.Hour)}}}
	for _, name := range []string{"ssh-host-trust", "ssh-credential", "rfs-credential"} {
		route := "/api/modules/server-manager/" + name
		for _, origin := range []string{"http://router.home:2233", "http://192.168.10.1:2233"} {
			r := httptest.NewRequest(http.MethodPost, origin+route, strings.NewReader("{}"))
			r.Header.Set("Origin", origin)
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
			w := httptest.NewRecorder()
			securedModuleProxy(auth).ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("unverified HTTP %s: %d", name, w.Code)
			}
		}
		r := httptest.NewRequest(http.MethodPost, "http://router.home"+route, nil)
		r.Header.Set("Origin", "https://router.home")
		r.AddCookie(&http.Cookie{Name: authCookieName, Value: "user-fixture"})
		w := httptest.NewRecorder()
		securedModuleProxy(auth).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("nonroot %s: %d", name, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "http://192.168.10.1:2233/api/modules/server-manager/local-access", nil)
	r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
	w := httptest.NewRecorder()
	securedModuleProxy(auth).ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"local_http":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if !serverManagerRootSession(auth, r) {
		t.Fatal("root fixture")
	}
	auth.config.AuthRequired = false
	if !serverManagerRootSession(auth, r) {
		t.Fatal("valid external root session must not depend on LAN login preference")
	}
}

func TestW45CRoutedLANProtectedRoutesWithoutLogin(t *testing.T) {
	a := &authManager{config: securityConfig{AuthRequired: true}, sessions: map[string]authSession{}}
	local := &net.TCPAddr{IP: net.ParseIP("192.168.10.1"), Port: 2233}
	for _, name := range []string{"ssh-host-trust", "ssh-credential", "rfs-credential"} {
		path := "/api/modules/server-manager/" + name
		limit := 4096
		if name == "ssh-credential" {
			limit = 65536
		}
		for _, peer := range []string{"192.168.1.42:50000", "8.8.8.8:50000"} {
			r := httptest.NewRequest(http.MethodPost, "http://192.168.10.1:2233"+path, strings.NewReader(strings.Repeat("x", limit+1)))
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local))
			r.RemoteAddr = peer
			r.Header.Set("Origin", "http://192.168.10.1:2233")
			w := httptest.NewRecorder()
			a.middleware(securedModuleProxy(a)).ServeHTTP(w, r)
			want := http.StatusRequestEntityTooLarge // reached existing body limit, no real socket access
			if peer == "8.8.8.8:50000" {
				want = http.StatusUnauthorized
			}
			if w.Code != want {
				t.Fatalf("%s / %s: %d != %d", name, peer, w.Code, want)
			}
		}
	}
	// The UI capability is computed by Core, independent of stored login flag.
	r := httptest.NewRequest(http.MethodGet, "http://192.168.10.1:2233/api/modules/server-manager/local-access", nil)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local))
	r.RemoteAddr = "192.168.1.42:50000"
	w := httptest.NewRecorder()
	a.middleware(securedModuleProxy(a)).ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"local_http":true`) || !strings.Contains(w.Body.String(), `"local_access":true`) || len(w.Result().Cookies()) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestW45CRequestAccessPolicy(t *testing.T) {
	a := &authManager{sessions: map[string]authSession{"root-fixture": {User: "root", ExpiresAt: time.Now().Add(time.Hour)}, "user-fixture": {User: "user", ExpiresAt: time.Now().Add(time.Hour)}}}
	for _, tc := range []struct {
		name                      string
		lan, optIn                bool
		cookie, origin, site      string
		wantRequired, wantAllowed bool
		wantCode                  int
	}{
		{"home anonymous", true, false, "", "", "", false, true, 204},
		{"home legacy flag true", true, true, "", "", "", false, true, 204},
		{"home legacy flag true root cookie", true, true, "root-fixture", "", "", false, true, 204},
		{"domain or WAN anonymous", false, false, "", "", "", true, false, 401},
		{"domain or WAN root", false, false, "root-fixture", "", "", true, true, 204},
		{"domain or WAN nonroot", false, false, "user-fixture", "", "", true, false, 401},
		{"home cross origin", true, false, "", "http://attacker.example", "", false, true, 403},
		{"home cross site", true, false, "", "", "cross-site", false, true, 403},
		{"home other origin same site", true, false, "", "", "same-site", false, true, 403},
		{"home same origin", true, false, "", "http://192.168.10.1:2233", "same-origin", false, true, 204},
		{"home wrong scheme", true, false, "", "https://192.168.10.1:2233", "", false, true, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.config.AuthRequired = tc.optIn
			r := withRouterForgeLAN(httptest.NewRequest(http.MethodPost, "http://192.168.10.1:2233/api/snapshot", nil), tc.lan)
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: authCookieName, Value: tc.cookie})
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				r.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if a.requiredFor(r) != tc.wantRequired || serverManagerAccessAllowed(a, r) != tc.wantAllowed {
				t.Fatal("wrong request access policy")
			}
			status := a.status(r)
			if status.Required != tc.wantRequired || status.Authenticated != tc.wantAllowed || (tc.lan && status.User != "") {
				t.Fatal("wrong auth status")
			}
			w := httptest.NewRecorder()
			a.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
			if w.Code != tc.wantCode {
				t.Fatalf("middleware %d, want %d", w.Code, tc.wantCode)
			}
		})
	}
	// The auth configuration route is public for bootstrap only; an external
	// anonymous caller cannot change the LAN preference or clear sessions.
	a.config.AuthRequired = false
	r := withRouterForgeLAN(httptest.NewRequest(http.MethodPost, "http://router.example/api/auth/config", strings.NewReader(`{"required":false}`)), false)
	r.Header.Set("Origin", "http://router.example")
	w := httptest.NewRecorder()
	a.handleConfig(w, r)
	if w.Code != 401 {
		t.Fatalf("anonymous external config: %d", w.Code)
	}
}

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServerManagerProxyReadOnly(t *testing.T) {
	if moduleSockets["server-manager"][0] != "/opt/var/run/routerforge-server-manager.sock" || modulePackageNames["server-manager"] != "routerforge-server-manager" || moduleMutationAPI("server-manager") {
		t.Fatal("server manager module contract")
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		w := httptest.NewRecorder()
		proxyModuleAPI(w, httptest.NewRequest(method, "/api/modules/server-manager/devices", nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatal(method, w.Code)
		}
	}
}

func TestServerManagerCredentialProxyGuard(t *testing.T) {
	const route = "/api/modules/server-manager/rfs-credential"
	auth := &authManager{config: securityConfig{AuthRequired: true}, sessions: map[string]authSession{"root-fixture": {User: "root", ExpiresAt: time.Now().Add(time.Hour)}}}
	for _, tc := range []struct {
		origin string
		cookie bool
	}{{"", true}, {"http://router", true}, {"https://elsewhere", true}, {"https://router", false}} {
		r := httptest.NewRequest(http.MethodPost, "http://router"+route, strings.NewReader("{}"))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
		if tc.cookie {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
		}
		w := httptest.NewRecorder()
		securedModuleProxy(auth).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("credential guard", tc, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://router"+route, strings.NewReader("{}"))
	r.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
	w := httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != 403 {
		t.Fatal("direct spoof", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "http://router"+route, strings.NewReader(strings.Repeat("x", 4097)))
	r.Header.Set("Origin", "https://router")
	r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
	w = httptest.NewRecorder()
	securedModuleProxy(auth).ServeHTTP(w, r)
	if w.Code != 413 {
		t.Fatal("body limit", w.Code)
	}
	for _, suffix := range []string{"/", "?x=1", "/other"} {
		r = httptest.NewRequest(http.MethodPost, "http://router"+route+suffix, nil)
		w = httptest.NewRecorder()
		securedModuleProxy(auth).ServeHTTP(w, r)
		if w.Code != 405 {
			t.Fatal("unexpected write path", suffix, w.Code)
		}
	}
}

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestW45CSSHCredentialProxyGuard(t *testing.T) {
	const route = "/api/modules/server-manager/ssh-credential"
	auth := &authManager{config: securityConfig{AuthRequired: true}, sessions: map[string]authSession{"root-fixture": {User: "root", ExpiresAt: time.Now().Add(time.Hour)}}}
	for _, tc := range []struct {
		origin string
		cookie bool
	}{{"", true}, {"http://router", true}, {"https://elsewhere", true}, {"https://router", false}, {"https://router/path", true}} {
		r := httptest.NewRequest(http.MethodPost, "http://router"+route, strings.NewReader("{}"))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
		if tc.cookie {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
		}
		w := httptest.NewRecorder()
		securedModuleProxy(auth).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(tc, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://router"+route, strings.NewReader("{}"))
	r.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
	w := httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != 403 {
		t.Fatal("direct spoof", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "http://router"+route, strings.NewReader(strings.Repeat("x", 65537)))
	r.Header.Set("Origin", "https://router")
	r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
	w = httptest.NewRecorder()
	securedModuleProxy(auth).ServeHTTP(w, r)
	if w.Code != 413 {
		t.Fatal("body limit", w.Code)
	}
	for _, p := range []string{route + "/", route + "?x=1", route + "?", route + "/other", "/api/modules/server-manager/%73sh-credential", "/api/modules/server-manager/devices"} {
		w = httptest.NewRecorder()
		securedModuleProxy(auth).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://router"+p, nil))
		if w.Code != 405 {
			t.Fatal(p, w.Code)
		}
	}
	if moduleMutationAPI("server-manager") {
		t.Fatal("broad module mutation enabled")
	}
}

func TestW45ERemoteTerminalProxyGuard(t *testing.T) {
	testRemoteSessionProxyGuard(t, "/api/modules/server-manager/terminal/ws")
	testRemoteSessionProxyGuard(t, "/api/modules/server-manager/sftp/ws")
}

func testRemoteSessionProxyGuard(t *testing.T, route string) {
	auth := &authManager{config: securityConfig{AuthRequired: true}, sessions: map[string]authSession{"root-fixture": {User: "root", ExpiresAt: time.Now().Add(time.Hour)}}}
	for _, tc := range []struct {
		origin string
		cookie bool
	}{{"", true}, {"http://router", true}, {"https://elsewhere", true}, {"https://router", false}} {
		r := httptest.NewRequest(http.MethodGet, "http://router"+route+"?connectionId=fixture", nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
		if tc.cookie {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "root-fixture"})
		}
		w := httptest.NewRecorder()
		securedModuleProxy(auth).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(tc, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "http://router"+route, nil)
	r.Header.Set(moduleMutationAuthorizationHeader, moduleMutationAuthorizationValue)
	w := httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != 403 {
		t.Fatal("direct spoof", w.Code)
	}
	for _, p := range []string{route + "/", route + "/other", "/api/modules/server-manager/%74erminal/ws", "/api/modules/server-manager/%73ftp/ws"} {
		if serverManagerTerminalRequest(httptest.NewRequest(http.MethodGet, p, nil)) {
			t.Fatal("unexpected terminal route", p)
		}
	}
	if serverManagerTerminalRequest(httptest.NewRequest(http.MethodPost, route, nil)) || moduleMutationAPI("server-manager") {
		t.Fatal("broad module mutation enabled")
	}
}

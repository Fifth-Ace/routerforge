package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestW46CDProtectedProxyRoute(t *testing.T) {
	for _, v := range []struct {
		path string
		want bool
	}{{"/api/modules/server-manager/proxy/ws", true}, {"/api/modules/server-manager/proxy/ws?connectionId=x", true}, {"/api/modules/server-manager/proxy/ws/", false}, {"/api/modules/admin/proxy/ws", false}, {"/api/modules/server-manager/backup/ws", true}, {"/api/modules/server-manager/backup-credentials/ws", true}, {"/api/modules/server-manager/backup/ws/", false}} {
		r := httptest.NewRequest(http.MethodGet, v.path, nil)
		if serverManagerTerminalRequest(r) != v.want {
			t.Fatalf("route=%s", v.path)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/modules/server-manager/proxy/ws", nil)
	w := httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized status=%d", w.Code)
	}
}

func TestPortableDownloadProtectedRoute(t *testing.T) {
	path := "/api/modules/server-manager/backup/download?connectionId=fixture"
	r := httptest.NewRequest(http.MethodPost, path, nil)
	if !serverManagerProtectedWrite(r) || !serverManagerPortableDownload(r) || moduleMutationBodyLimitForRequest(r, "server-manager") != 4096 {
		t.Fatal("download route")
	}
	if serverManagerPortableDownload(httptest.NewRequest(http.MethodGet, path, nil)) || serverManagerPortableDownload(httptest.NewRequest(http.MethodPost, "/api/modules/server-manager/backup/download/", nil)) {
		t.Fatal("unexpected route")
	}
	w := httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized status=%d", w.Code)
	}
}

// The two RFF routes share the established LAN/root and exact-origin policy.
// A missing fixture socket proves the WS passed the gate without a real module.
func TestPortableBackupDirectLAN(t *testing.T) {
	old := moduleSockets["server-manager"]
	moduleSockets["server-manager"] = []string{filepath.Join(t.TempDir(), "missing.sock")}
	t.Cleanup(func() { moduleSockets["server-manager"] = old })
	a := &authManager{config: securityConfig{AuthRequired: true}, sessions: map[string]authSession{}}
	for _, route := range []struct {
		method, path string
		allowed      int
	}{
		{http.MethodGet, "/api/modules/server-manager/backup-credentials/ws", http.StatusServiceUnavailable},
		{http.MethodPost, "/api/modules/server-manager/backup/download", http.StatusRequestEntityTooLarge},
	} {
		for _, tc := range []struct {
			peer, origin string
			forwarded    bool
			want         int
		}{
			{"192.168.10.42:50000", "http://192.168.10.1:2233", false, route.allowed},
			{"192.168.10.42:50000", "http://attacker.example", false, http.StatusForbidden},
			{"8.8.8.8:50000", "http://192.168.10.1:2233", false, http.StatusForbidden},
			{"192.168.10.42:50000", "http://192.168.10.1:2233", true, http.StatusForbidden},
		} {
			var body string
			if route.method == http.MethodPost {
				body = strings.Repeat("x", 4097)
			}
			r := httptest.NewRequest(route.method, "http://192.168.10.1:2233"+route.path, strings.NewReader(body))
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.168.10.1"), Port: 2233}))
			r.RemoteAddr = tc.peer
			r.Header.Set("Origin", tc.origin)
			if tc.forwarded {
				r.Header.Set("X-Forwarded-For", tc.peer)
			}
			w := httptest.NewRecorder()
			securedModuleProxy(a).ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("%s / %s / %s / forwarded=%v: %d != %d", route.path, tc.peer, tc.origin, tc.forwarded, w.Code, tc.want)
			}
		}
	}
}

func TestNativeManagementRoutes(t *testing.T) {
	for _, v := range []struct {
		path  string
		limit int64
	}{
		{"/api/modules/server-manager/management-credential", 4096},
		{"/api/modules/server-manager/management-backup", 65536},
		{"/api/modules/server-manager/management-download?connectionId=x&etag=y", 4096},
		{"/api/modules/server-manager/management-import?connectionId=x&etag=y", 0},
	} {
		r := httptest.NewRequest(http.MethodPost, v.path, nil)
		if !serverManagerProtectedWrite(r) || moduleMutationBodyLimitForRequest(r, "server-manager") != v.limit {
			t.Fatal(v.path)
		}
		w := httptest.NewRecorder()
		proxyModuleAPI(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal(v.path, w.Code)
		}
	}
}

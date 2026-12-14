package main

import (
	"net/http"
	"net/http/httptest"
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

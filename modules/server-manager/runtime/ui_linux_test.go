package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerManagerUIBundleIsServedByModule(t *testing.T) {
	ui := t.TempDir()
	if err := os.WriteFile(filepath.Join(ui, "index.html"), []byte("<div id=app></div>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(ui, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "assets", "entry.js"), []byte("export const ready=true"), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerServerManagerUI(mux, ui)

	index := httptest.NewRecorder()
	mux.ServeHTTP(index, httptest.NewRequest(http.MethodGet, "/v1/ui/index.html", nil))
	if index.Code != http.StatusOK || !strings.Contains(index.Body.String(), `id=app`) {
		t.Fatalf("index response: %d %q", index.Code, index.Body.String())
	}
	asset := httptest.NewRecorder()
	mux.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/v1/ui/assets/entry.js", nil))
	if asset.Code != http.StatusOK || asset.Body.String() != "export const ready=true" {
		t.Fatalf("asset response: %d %q", asset.Code, asset.Body.String())
	}
	method := httptest.NewRecorder()
	mux.ServeHTTP(method, httptest.NewRequest(http.MethodPost, "/v1/ui/index.html", nil))
	if method.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status: %d", method.Code)
	}
}

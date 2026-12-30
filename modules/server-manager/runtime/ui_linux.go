package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// The module owns its static bundle. Core only authenticates and proxies the
// /api/modules/<id>/ui path; it never evaluates or rewrites module JavaScript.
func registerServerManagerUI(mux *http.ServeMux, uiPath string) {
	uiPath = filepath.Clean(uiPath)
	files := http.FileServer(http.Dir(uiPath))
	mux.HandleFunc("/v1/ui", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		http.Redirect(w, r, "/v1/ui/index.html", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/v1/ui/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, "/v1/ui/")
		clean := filepath.Clean(rel)
		if clean == "." || clean == "index.html" {
			data, err := os.ReadFile(filepath.Join(uiPath, "index.html"))
			if err != nil {
				http.Error(w, "Server Manager UI unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			if r.Method == http.MethodGet {
				_, _ = w.Write(data)
			}
			return
		}
		if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		clone := r.Clone(r.Context())
		clone.URL.Path = "/" + filepath.ToSlash(clean)
		files.ServeHTTP(w, clone)
	})
}

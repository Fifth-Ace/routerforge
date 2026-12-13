package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/liveservice"
)

func TestLiveServiceCoreAssetOverlay(t *testing.T) {
	const asset = "_app/immutable/chunks/live-example.js"
	original := []byte("export const value = 1;")
	replacement := []byte("export const value = 2;")
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	f := liveservice.Feed{Schema: 1, Revision: 1, IssuedAt: now, ExpiresAt: now.Add(time.Hour), Entries: []liveservice.Entry{{ID: "HF-test", Type: "HOTFIX", Title: liveservice.Text{EN: "Example"}, Message: liveservice.Text{EN: "Example"}, Target: liveservice.Target{Module: "core", Versions: []string{"1.1.0~beta.3"}, Channels: []string{"beta"}, Architectures: []string{"mipsel-3.4"}}, Assets: []liveservice.Asset{{Path: asset, OriginalSHA256: liveservice.Digest(original), Content: replacement}}}}}
	raw, err := liveservice.Sign(key, f)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(raw) }))
	defer server.Close()
	svc := liveservice.New(liveservice.Config{PublicKey: pub, URL: server.URL, StatePath: filepath.Join(t.TempDir(), "state"), Device: func() liveservice.Device {
		return liveservice.Device{Channel: "beta", Architecture: "mipsel-3.4", Versions: map[string]string{"core": "1.1.0~beta.3"}}
	}, ReadAsset: func(context.Context, string, string) ([]byte, error) { return original, nil }})
	svc.Refresh(context.Background())
	if err = svc.Apply(context.Background(), "HF-test"); err != nil {
		t.Fatal(err)
	}
	fs := fstest.MapFS{asset: &fstest.MapFile{Data: original}}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/"+asset, nil)
	if !serveLiveCoreAsset(svc, fs, w, r, asset) || !bytes.Equal(w.Body.Bytes(), replacement) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("overlay not served")
	}
	if err = svc.Rollback("HF-test"); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	if serveLiveCoreAsset(svc, fs, w, r, asset) || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("rollback or revalidation failed")
	}
}
func TestLiveServiceModuleResponse(t *testing.T) {
	original := []byte(".card{padding:10px}")
	patched := []byte(".card{padding:6px}")
	a := liveservice.Asset{Path: "/v1/ui/assets/style.css", OriginalSHA256: liveservice.Digest(original), Content: patched}
	for _, tt := range []struct {
		name       string
		body, want []byte
		head       bool
	}{{"match", original, patched, false}, {"changed", []byte("other"), []byte("other"), false}, {"head", original, nil, true}} {
		t.Run(tt.name, func(t *testing.T) {
			r := &http.Response{StatusCode: 200, Header: http.Header{"Cache-Control": []string{"no-cache"}}, ContentLength: int64(len(tt.body)), Body: io.NopCloser(bytes.NewReader(tt.body))}
			if err := applyLiveModuleResponse(r, a, tt.head); err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(r.Body)
			if !bytes.Equal(b, tt.want) {
				t.Fatalf("body %q", b)
			}
			if tt.name == "match" && (!strings.Contains(r.Header.Get("ETag"), liveservice.Digest(patched)) || r.ContentLength != int64(len(patched))) {
				t.Fatal("replacement metadata")
			}
		})
	}
	req := httptest.NewRequest("HEAD", "/api/modules/monitoring/ui/assets/style.css", nil)
	req.Header.Set("If-None-Match", "old")
	req.Header.Set("Range", "bytes=0-4")
	prepareLiveModuleRequest(req)
	if req.Method != "GET" || req.Header.Get("If-None-Match") != "" || req.Header.Get("Range") != "" {
		t.Fatal("conditional upstream request")
	}
}

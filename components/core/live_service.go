package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/liveservice"
)

// The release contains only a public verification key. The developer's signing
// key is generated and stored outside the repository by the publisher.
//
//go:embed embedded/live-service-public-key.txt
var liveServicePublicKey string

const liveServiceFeedURL = "https://raw.githubusercontent.com/Fifth-Ace/routerforge/dev/live-service/feed.json"
const liveServiceStatePath = "/opt/etc/routerforge/live-service.json"

var liveServiceRuntime atomic.Pointer[liveservice.Service]

func liveServiceDevice(build string) liveservice.Device {
	versions := map[string]string{"core": build}
	installed := readInstalledPackages()
	for id, pkg := range modulePackageNames {
		if installed[pkg] != "" {
			versions[id] = installed[pkg]
		}
	}
	if v := installed["routerforge-profiling"]; v != "" {
		versions["profiling"] = v
	}
	return liveservice.Device{Channel: defaultReleaseChannel(), Architecture: normalizedReleaseTarget(), Versions: versions}
}

func registerLiveService(mux *http.ServeMux, auth *authManager, original fs.FS, build string) *liveservice.Service {
	key, _ := hex.DecodeString(strings.TrimSpace(liveServicePublicKey))
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.Host != "raw.githubusercontent.com" || len(via) > 3 {
			return errors.New("unexpected live feed redirect")
		}
		return nil
	}}
	svc := liveservice.New(liveservice.Config{
		PublicKey: ed25519.PublicKey(key), URL: liveServiceFeedURL, StatePath: liveServiceStatePath, Client: client,
		Device:              func() liveservice.Device { return liveServiceDevice(build) },
		IntegratedCoreFixes: liveservice.NativeCoreFixes(),
		ReadAsset: func(ctx context.Context, module, p string) ([]byte, error) {
			if !liveservice.AssetPath(module, p) {
				return nil, errors.New("invalid UI asset")
			}
			if module == "core" {
				return fs.ReadFile(original, p)
			}
			return readModuleRaw(ctx, module, p, 4*time.Second)
		},
	})
	liveServiceRuntime.Store(svc)
	mux.HandleFunc("/api/live-service", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if auth.requiredFor(r) {
			user, ok := auth.sessionUser(r)
			if !ok || user != "root" {
				writeAuthJSON(w, 403, map[string]string{"error": "root session required"})
				return
			}
		}
		switch r.Method {
		case http.MethodGet:
			svc.Refresh(r.Context())
			writeAuthJSON(w, 200, svc.Status())
		case http.MethodPost:
			if r.Header.Get("Origin") == "" || !sameOriginRequest(r) {
				writeAuthJSON(w, 403, map[string]string{"error": "same-origin request required"})
				return
			}
			var request struct {
				Action      string                   `json:"action"`
				ID          string                   `json:"id,omitempty"`
				Preferences *liveservice.Preferences `json:"preferences,omitempty"`
			}
			if err := decodeSmallJSON(w, r, &request); err != nil {
				writeAuthJSON(w, 400, map[string]string{"error": "invalid request"})
				return
			}
			var err error
			switch request.Action {
			case "settings":
				if request.Preferences == nil {
					err = errors.New("preferences required")
				} else {
					err = svc.SetPreferences(*request.Preferences)
				}
			case "apply":
				err = svc.Apply(r.Context(), request.ID)
			case "rollback":
				err = svc.Rollback(request.ID)
			case "dismiss":
				err = svc.Dismiss(request.ID)
			default:
				err = errors.New("unknown action")
			}
			if err != nil {
				writeAuthJSON(w, 409, map[string]string{"error": err.Error()})
				return
			}
			writeAuthJSON(w, 200, svc.Status())
		default:
			w.Header().Set("Allow", "GET, POST")
			writeAuthJSON(w, 405, map[string]string{"error": "method not allowed"})
		}
	})
	if len(key) == ed25519.PublicKeySize {
		go svc.Run(context.Background())
	}
	return svc
}

func serveLiveCoreAsset(svc *liveservice.Service, original fs.FS, w http.ResponseWriter, r *http.Request, p string) bool {
	if !liveservice.AssetPath("core", p) {
		return false
	}
	// Revalidate compiled UI resources from the first Live Service release so
	// a later overlay or rollback cannot be hidden behind immutable browser cache.
	w.Header().Set("Cache-Control", "no-cache")
	a, ok := svc.Candidate("core", p)
	if !ok {
		return false
	}
	b, err := fs.ReadFile(original, p)
	if err != nil {
		return false
	}
	replacement, ok := a.Replacement(b)
	if !ok {
		return false
	}
	w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(p)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", `"`+liveservice.Digest(replacement)+`"`)
	http.ServeContent(w, r, path.Base(p), time.Time{}, bytes.NewReader(replacement))
	return true
}

func liveModuleAsset(module, p string) (liveservice.Asset, bool) {
	svc := liveServiceRuntime.Load()
	if svc == nil {
		return liveservice.Asset{}, false
	}
	return svc.Candidate(module, p)
}
func prepareLiveModuleRequest(req *http.Request) {
	for _, h := range []string{"Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"} {
		req.Header.Del(h)
	}
	req.Header.Set("Accept-Encoding", "identity")
	if req.Method == http.MethodHead {
		req.Method = http.MethodGet
	}
}
func applyLiveModuleResponse(resp *http.Response, a liveservice.Asset, head bool) error {
	if resp.StatusCode != http.StatusOK || resp.Body == nil || resp.Header.Get("Content-Encoding") != "" || resp.ContentLength > liveservice.MaxOriginal {
		return nil
	}
	// Preserve every original byte even when the expected digest is different.
	b, err := io.ReadAll(io.LimitReader(resp.Body, liveservice.MaxOriginal+1))
	if err != nil {
		_ = resp.Body.Close()
		return err
	}
	if len(b) > liveservice.MaxOriginal {
		resp.Body = &liveServiceJoinedBody{Reader: io.MultiReader(bytes.NewReader(b), resp.Body), Closer: resp.Body}
		return nil
	}
	_ = resp.Body.Close()
	if replacement, ok := a.Replacement(b); ok {
		b = replacement
		resp.Header.Set("Cache-Control", "no-store")
		resp.Header.Set("ETag", `"`+liveservice.Digest(b)+`"`)
		resp.Header.Del("Last-Modified")
		resp.Header.Del("Content-MD5")
		resp.Header.Del("Digest")
		resp.Header.Del("Accept-Ranges")
	}
	resp.ContentLength = int64(len(b))
	resp.Header.Set("Content-Length", strconv.Itoa(len(b)))
	resp.Body = io.NopCloser(bytes.NewReader(b))
	if head {
		resp.Body = http.NoBody
	}
	return nil
}

type liveServiceJoinedBody struct {
	io.Reader
	io.Closer
}

func liveModuleRevalidate(module, p string) bool {
	return liveServiceRuntime.Load() != nil && liveservice.AssetPath(module, p)
}

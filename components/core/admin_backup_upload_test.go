package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/backupupload"
)

func backupUploadHeaders(r *http.Request) {
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set(backupupload.ConfirmHeader, backupupload.ConfirmValue)
	r.Header.Set(backupupload.FormatHeader, "tar.gz")
}

func TestAdminBackupUploadRouteAuthorizationAndScope(t *testing.T) {
	auth, token := testAdminAuthManager()
	for _, tc := range []struct {
		name, path, origin string
		authenticated      bool
		status             int
	}{
		{"cross origin", backupupload.CorePath, "http://evil.local", true, 403},
		{"missing session", backupupload.CorePath, "http://router.local", false, 401},
		{"adjacent ordinary limit", "/api/modules/admin/files/universal-backup/import", "http://router.local", true, 413},
		{"case alias retains limit", "/api/modules/ADMIN/files/universal-backup/upload", "http://router.local", true, 413},
		{"trailing slash retains limit", backupupload.CorePath + "/", "http://router.local", true, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(strings.Repeat("x", 9<<10)))
			r.Host = "router.local"
			r.Header.Set("Origin", tc.origin)
			backupUploadHeaders(r)
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
			if tc.authenticated {
				r.AddCookie(&http.Cookie{Name: authCookieName, Value: token})
			}
			w := httptest.NewRecorder()
			securedModuleProxy(auth)(w, r)
			if w.Code != tc.status {
				t.Fatalf("status=%d want %d %s", w.Code, tc.status, w.Body.String())
			}
		})
	}
	r := httptest.NewRequest("POST", backupupload.CorePath, strings.NewReader("x"))
	backupUploadHeaders(r)
	r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
	w := httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != 403 {
		t.Fatalf("unguarded route status=%d", w.Code)
	}
	r = httptest.NewRequest("POST", backupupload.CorePath, strings.NewReader("x"))
	backupUploadHeaders(r)
	r.ContentLength = backupupload.MaxArchiveBytes + 1
	r = markAdminMutationAuthorized(r)
	w = httptest.NewRecorder()
	proxyModuleAPI(w, r)
	if w.Code != 413 {
		t.Fatalf("oversized route status=%d", w.Code)
	}
}

// A real HTTP server with a short ordinary read timeout and a Unix upstream.
// Do not send the second half until the upstream sees the first half. This
// would deadlock under the ordinary buffering path, or fail its body limit.
func TestAdminBackupUploadStreamsThroughCore(t *testing.T) {
	dir, e := os.MkdirTemp("", "rfu-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "a.sock")
	listener, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	payload := bytes.Repeat([]byte("x"), 128<<10)
	first := make(chan bool, 1)
	upstream := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := make([]byte, len(payload)/2)
		_, e := io.ReadFull(r.Body, prefix)
		first <- e == nil && bytes.Equal(prefix, payload[:len(prefix)]) && r.URL.Path == "/v1/files/universal-backup/upload" && r.Header.Get(adminMutationAuthorizationHeader) == adminMutationAuthorizationValue && r.ContentLength == int64(len(payload))
		tail, e := io.ReadAll(r.Body)
		if e != nil || !bytes.Equal(tail, payload[len(prefix):]) {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})}
	go upstream.Serve(listener)
	defer upstream.Close()
	old := moduleSockets
	moduleSockets = map[string][]string{"admin": {socket}}
	defer func() { moduleSockets = old }()
	auth, token := testAdminAuthManager()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(securedModuleProxy(auth)))
	srv.Config.ReadTimeout = 500 * time.Millisecond
	srv.Start()
	defer srv.Close()
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	req, e := http.NewRequest("POST", srv.URL+backupupload.CorePath, pr)
	if e != nil {
		t.Fatal(e)
	}
	req.ContentLength = int64(len(payload))
	backupUploadHeaders(req)
	req.AddCookie(&http.Cookie{Name: authCookieName, Value: token})
	// Session and same-origin are verified by the real secured proxy.
	req.Header.Set("Origin", srv.URL)
	result := make(chan int, 1)
	go func() {
		resp, e := (&http.Client{Timeout: 6 * time.Second}).Do(req)
		if e != nil {
			result <- 0
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		result <- resp.StatusCode
	}()
	go func() { _, _ = pw.Write(payload[:len(payload)/2]) }()
	select {
	case ok := <-first:
		if !ok {
			t.Fatal("wrong upstream body or identity")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Core did not stream first half")
	}
	time.Sleep(650 * time.Millisecond) // greater than the unmodified ordinary deadline
	if _, e = pw.Write(payload[len(payload)/2:]); e != nil {
		t.Fatal(e)
	}
	pw.Close()
	select {
	case status := <-result:
		if status != 200 {
			t.Fatal(status)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("upload stalled")
	}
}

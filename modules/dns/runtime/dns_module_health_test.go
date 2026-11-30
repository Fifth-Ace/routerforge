package main

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDNSLocalAPIReadiness(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		pass       bool
	}{
		{"ready", `{"ok":true,"module":"dns","version":"fixture","api_version":1,"data_ready":false}`, 200, true},
		{"stale", `{"ok":true,"module":"dns","version":"old","api_version":1}`, 200, false},
		{"html", `<!doctype html>`, 200, false},
		{"redirect", `{}`, 302, false},
		{"wrong_module", `{"ok":true,"module":"core","version":"fixture","api_version":1}`, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Short socket pathname avoids Linux's sockaddr_un length limit.
			dir, e := os.MkdirTemp("", "rf-dns-health-")
			if e != nil {
				t.Fatal(e)
			}
			defer os.RemoveAll(dir)
			path := filepath.Join(dir, "s")
			l, e := net.Listen("unix", path)
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/health" {
					t.Error(r.URL.Path)
				}
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			})}
			go server.Serve(l)
			defer server.Close()
			if e = waitDNSModuleHealth(path, "fixture", 200*time.Millisecond); (e == nil) != tc.pass {
				t.Fatal(e)
			}
		})
	}
}

// Exercise the actual postinst in a disposable directory. No real Entware
// files, processes or service manager are used by this regression test.
func TestDNSPostinstReadiness(t *testing.T) {
	raw, err := os.ReadFile("../packaging/postinst")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"already-ready", "starts", "api-failure", "start-failure", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "rf-postinst-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			opt := filepath.Join(dir, "opt")
			for _, name := range []string{"bin", "etc/init.d", "etc/routerforge/modules-disabled", "var/run", "var/log"} {
				if err = os.MkdirAll(filepath.Join(opt, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			put := func(path, value string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(value), 0700); err != nil {
					t.Fatal(err)
				}
			}
			marker := filepath.Join(opt, "etc/routerforge/module-abi-v1")
			put(marker, "")
			if mode == "disabled" {
				put(filepath.Join(opt, "etc/routerforge/modules-disabled/dns"), "")
			}
			logPath := filepath.Join(dir, "calls")
			ready := filepath.Join(dir, "ready")
			if mode == "already-ready" {
				l, e := net.Listen("unix", filepath.Join(opt, "var/run/routerforge-dns.sock"))
				if e != nil {
					t.Fatal(e)
				}
				defer l.Close()
				put(ready, "")
			}
			put(filepath.Join(opt, "bin/routerforge-dns"), "#!/bin/sh\n[ \"$1\" = -check-health ] && [ -f '"+ready+"' ]\n")
			init := "#!/bin/sh\nprintf '%s\\n' \"$1\" >> '" + logPath + "'\n"
			if mode == "start-failure" {
				init += "[ \"$1\" != start ]\n"
			} else if mode != "api-failure" {
				init += "[ \"$1\" != start ] || : > '" + ready + "'\n"
			}
			put(filepath.Join(opt, "etc/init.d/S91routerforge-dns"), init)
			script := filepath.Join(dir, "postinst")
			put(script, strings.ReplaceAll(string(raw), "/opt", opt))
			out, e := exec.Command("/bin/sh", script).CombinedOutput()
			wantFail := mode == "api-failure" || mode == "start-failure"
			if (e != nil) != wantFail {
				t.Fatalf("unexpected result %v: %s", e, out)
			}
			calls, _ := os.ReadFile(logPath)
			wantCalls := "stop\nstart\n"
			if mode == "already-ready" || mode == "disabled" {
				wantCalls = ""
			}
			if string(calls) != wantCalls {
				t.Fatalf("service actions %q, want %q", calls, wantCalls)
			}
		})
	}
}

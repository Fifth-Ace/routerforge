package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	so "github.com/Fifth-Ace/routerforge/internal/platform/serviceobserve"
)

type recoveryContextKey struct{}

func recoveryBinaryPaths(id string) []string {
	switch so.RecoveryIntegration(id) {
	case "nfqws2":
		return []string{"/opt/usr/bin/nfqws2", "/opt/bin/nfqws2"}
	case "adguard-home":
		return []string{"/opt/AdGuardHome/AdGuardHome", "/opt/bin/AdGuardHome"}
	}
	return nil
}
func recoveryUnknown(id, reason string) so.RecoveryObservation {
	return so.RecoveryObservation{ID: id, State: "unknown", Reason: reason}
}
func recoverySafeExecutable(path string) (os.FileInfo, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 {
		return nil, fmt.Errorf("unsafe executable")
	}
	return st, nil
}

// Exact /proc executable identity, rather than a substring match against argv.
// Ambiguous aliases or unreadable evidence do not mean the service is stopped.
func recoveryProcessState(proc string, binaries []os.FileInfo, integration string) string {
	entries, e := os.ReadDir(proc)
	if e != nil || len(entries) > 16384 {
		return "unknown"
	}
	ambiguous := false
	observedExecutable := false
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		if _, e := strconv.Atoi(ent.Name()); e != nil {
			continue
		}
		path := filepath.Join(proc, ent.Name(), "exe")
		dest, e := os.Readlink(path)
		if os.IsNotExist(e) {
			// Kernel threads and vanished PIDs have no executable. A named
			// integration process without identity is ambiguous, not stopped.
			if b, err := os.ReadFile(filepath.Join(proc, ent.Name(), "comm")); err == nil {
				name := strings.ToLower(strings.TrimSpace(string(b)))
				if (integration == "nfqws2" && (name == "nfqws" || name == "nfqws2")) || (integration == "adguard-home" && name == "adguardhome") {
					ambiguous = true
				}
			} else if !os.IsNotExist(err) {
				ambiguous = true
			}
			continue
		}
		if e != nil {
			ambiguous = true
			continue
		}
		st, e := os.Stat(path)
		if e == nil {
			observedExecutable = true
			for _, b := range binaries {
				if os.SameFile(st, b) {
					return "running"
				}
			}
		}
		if e != nil && !os.IsNotExist(e) {
			ambiguous = true
		}
		name := strings.ToLower(filepath.Base(strings.TrimSuffix(dest, " (deleted)")))
		if (integration == "nfqws2" && (name == "nfqws" || name == "nfqws2")) || (integration == "adguard-home" && name == "adguardhome") {
			ambiguous = true
		}
	}
	if ambiguous || !observedExecutable {
		return "unknown"
	}
	return "stopped"
}

// Caller holds the watchdog mutex for execution, but GET takes only a brief
// snapshot. No command or script is executed by this observer.
func observeAdminRecovery(id string, watchdogEnabled bool) so.RecoveryObservation {
	integration := so.RecoveryIntegration(id)
	if integration == "" || watchdogEnabled {
		return recoveryUnknown(id, "unsupported-or-watchdog-enabled")
	}
	dir, e := os.Lstat(serviceInitDir)
	if e != nil || !dir.IsDir() || dir.Mode().Perm()&0022 != 0 {
		return recoveryUnknown(id, "unsafe-init-directory")
	}
	path := filepath.Join(serviceInitDir, id)
	if integration == "adguard-home" {
		other := "S99adguardhome"
		if id == other {
			other = "S99AdGuardHome"
		}
		if _, e := os.Lstat(filepath.Join(serviceInitDir, other)); !os.IsNotExist(e) {
			return recoveryUnknown(id, "ambiguous-init-scripts")
		}
	}
	st, e := recoverySafeExecutable(path)
	if e != nil || st.Size() > 64<<10 {
		return recoveryUnknown(id, "unsafe-or-missing-script")
	}
	f, e := os.Open(path)
	if e != nil {
		return recoveryUnknown(id, "script-unreadable")
	}
	actual, e := f.Stat()
	if e != nil || !os.SameFile(st, actual) {
		f.Close()
		return recoveryUnknown(id, "script-changed")
	}
	b, e := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	f.Close()
	if e != nil || int64(len(b)) != st.Size() {
		return recoveryUnknown(id, "script-unreadable")
	}
	digest := sha256.New()
	digest.Write(b)
	binaries := []os.FileInfo{}
	for _, path := range recoveryBinaryPaths(id) {
		bi, e := recoverySafeExecutable(path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return recoveryUnknown(id, "unsafe-binary")
		}
		binaries = append(binaries, bi)
		fmt.Fprintf(digest, "\x00%s\x00%d\x00%d", path, bi.Size(), bi.ModTime().UnixNano())
	}
	if len(binaries) == 0 {
		return recoveryUnknown(id, "binary-missing")
	}
	state := recoveryProcessState("/proc", binaries, integration)
	if state == "unknown" {
		return recoveryUnknown(id, "process-evidence-ambiguous")
	}
	return so.RecoveryObservation{ID: id, State: state, Pin: hex.EncodeToString(digest.Sum(nil))}
}
func handleAdminRecovery(w http.ResponseWriter, r *http.Request) {
	if !so.RecoveryPlatform(runtime.GOOS, runtime.GOARCH, version) {
		writeJSON(w, 503, map[string]string{"error": "automation recovery requires Dev ARM64"})
		return
	}
	// This endpoint is private to the Core Unix-socket client, and the Core
	// HTTP proxy rejects it. Socket mode is 0600; no external HTTP route.
	if r.Header.Get(adminMutationAuthorizationHeader) != adminMutationAuthorizationValue {
		writeJSON(w, 403, map[string]string{"error": "Core required"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		id := q.Get("id")
		if len(q) != 1 || len(q["id"]) != 1 || so.RecoveryIntegration(id) == "" {
			writeJSON(w, 400, map[string]string{"error": "invalid target"})
			return
		}
		adminWatchdogs.mu.Lock()
		enabled := adminWatchdogs.config.Items[so.RecoveryIntegration(id)].Enabled
		adminWatchdogs.mu.Unlock()
		writeJSON(w, 200, observeAdminRecovery(id, enabled))
	case http.MethodPost:
		var req so.RecoveryRequest
		if decodeMutationJSON(w, r, &req) != nil || req.ID != req.ConfirmID || so.RecoveryIntegration(req.ID) == "" || !so.RecoveryPinOK(req.Pin) || r.URL.RawQuery != "" {
			writeJSON(w, 400, map[string]string{"error": "invalid recovery request"})
			return
		}
		// Reuse the existing transaction, package lease, command and readback path.
		// The context key is private to this handler, never derived from an HTTP header.
		clone := r.Clone(context.WithValue(r.Context(), recoveryContextKey{}, req.Pin))
		clone.URL.Path = "/v1/services/" + req.ID + "/action"
		clone.URL.RawPath = ""
		body, _ := json.Marshal(serviceActionRequest{Action: "restart", ConfirmID: req.ID})
		clone.Body = io.NopCloser(bytes.NewReader(body))
		clone.ContentLength = int64(len(body))
		handleServiceAction(w, clone)
	default:
		writeJSON(w, 405, map[string]string{"error": "GET or POST required"})
	}
}

// The service transaction owns the shared package lease and watchdog mutex.
// Reject a running, changed, missing, ambiguous or watchdog-managed target.
func adminRecoveryPrecheck(id, pin string) bool {
	o := observeAdminRecovery(id, adminWatchdogs.config.Items[so.RecoveryIntegration(id)].Enabled)
	return o.State == "stopped" && o.Pin == pin && so.RecoveryPinOK(pin)
}
func adminRecoveryReadback(parent context.Context, id, pin string) bool {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	for {
		if ctx.Err() != nil {
			return false
		}
		o := observeAdminRecovery(id, false)
		if o.State == "running" && o.Pin == pin {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
}

package main

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"github.com/Fifth-Ace/routerforge/internal/platform/netdoctor"
)

var doctorLocalSlot = make(chan struct{}, 1)

// Standalone Network Tools uses the same probe as the distributed local observer.
// This is an explicitly requested single check, not a second background scheduler.
func registerDoctorLocal(mux *http.ServeMux, auth *authManager) {
	mux.HandleFunc("/api/platform/network-doctor-local", func(w http.ResponseWriter, r *http.Request) {
		reject := func(code int, msg string) { writeAuthJSON(w, code, map[string]string{"error": msg}) }
		if r.Method != http.MethodPost {
			reject(405, "POST required")
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			reject(400, "INVALID_TARGET")
			return
		}
		if !serverManagerAccessAllowed(auth, r) || !serverManagerProtectedOrigin(r, serverManagerLocalHTTP) {
			reject(403, "DOCTOR_ROOT_SESSION_REQUIRED")
			return
		}
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			reject(415, "JSON required")
			return
		}
		var spec netdoctor.Spec
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		var extra any
		if dec.Decode(&spec) != nil || dec.Decode(&extra) != io.EOF {
			reject(400, "INVALID_TARGET")
			return
		}
		t, err := netdoctor.Normalize(spec)
		if err != nil {
			reject(400, err.Error())
			return
		}
		select {
		case doctorLocalSlot <- struct{}{}:
			defer func() { <-doctorLocalSlot }()
		default:
			reject(409, "DOCTOR_BUSY")
			return
		}
		result := netdoctor.Probe(r.Context(), t)
		writeAuthJSON(w, 200, map[string]any{"target": t, "result": result})
	})
}

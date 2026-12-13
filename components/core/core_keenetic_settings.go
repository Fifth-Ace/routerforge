package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
)

var coreKeeneticMu sync.Mutex

func coreKeeneticHandler(w http.ResponseWriter, r *http.Request) {
	coreKeeneticMu.Lock()
	defer coreKeeneticMu.Unlock()
	m := keeneticrci.DefaultManager()
	switch r.Method {
	case http.MethodGet:
		writeAuthJSON(w, http.StatusOK, m.Status(r.Context()))
	case http.MethodPost:
		if !sameOriginRequest(r) || (routerForgeTrustedLAN(r) && !routerForgeLANOrigin(r)) || strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			writeAuthJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
			return
		}
		if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			writeAuthJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "application/json required"})
			return
		}
		var request struct {
			Action  string `json:"action"`
			Token   string `json:"token,omitempty"`
			Replace bool   `json:"replace,omitempty"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&request) != nil || dec.Decode(new(any)) != io.EOF {
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid integration request"})
			return
		}
		var result keeneticrci.Status
		var err error
		switch request.Action {
		case "check":
			result = m.Status(r.Context())
		case "manual":
			result, err = m.Manual(r.Context(), request.Token)
		case "automatic":
			result, err = m.Automatic(r.Context(), request.Replace)
		case "forget":
			result, err = m.Forget(r.Context())
		default:
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown integration action"})
			return
		}
		if err != nil {
			writeAuthJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeAuthJSON(w, http.StatusOK, result)
	default:
		methodNotAllowedJSON(w, "GET, POST")
	}
}

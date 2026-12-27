package dnsrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxAPIBytes int64 = MaxConfigBytes

type API struct {
	Service         http.Handler
	LifetimeEnabled bool
	LifetimeArmed   bool
	Store           *ConfigStore
	UI              string
	Shadow          *ShadowForwarder
	Lifecycle       *LifecycleManager
	TrialM          *NDMCTrialM
	ManagedN        *ManagedTrialN
	LedgerO         *LedgerStoreO
	DurableO2       *DurableManagerO2
	StartupO3       *StartupManagerO3
}

func NewAPI(store *ConfigStore, ui string) *API { return &API{Store: store, UI: ui} }

func respondJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, err error) {
	respondJSON(w, status, map[string]any{"error": err.Error()})
}
func requireMutation(w http.ResponseWriter, r *http.Request, action string) bool {
	if r.Header.Get("X-RouterForge-Action") != action {
		fail(w, http.StatusForbidden, errors.New("X-RouterForge-Action header required"))
		return false
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, http.StatusUnsupportedMediaType, errors.New("application/json required"))
		return false
	}
	return true
}
func decodeBody(r *http.Request, dest any, limit int64) error {
	if r.ContentLength > limit {
		return errors.New("payload too large")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, limit+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON objects are not permitted")
		}
		return err
	}
	return nil
}
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	if a.Service != nil {
		mux.Handle("/v1/service/", a.Service)
	}
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		respondJSON(w, http.StatusOK, map[string]any{
			"component": "dns-router",
			"status":    "ok",
		})
	})
	mux.HandleFunc("/v1/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		cfg, rev, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		active := a.Shadow != nil && a.Shadow.Active()
		if a.Lifecycle != nil {
			active = a.Lifecycle.Status().Active
		}
		if service, ok := a.Service.(interface{ ActiveState() bool }); ok {
			active = service.ActiveState()
		}
		interception := false
		if service, ok := a.Service.(interface{ InterceptionState() bool }); ok {
			interception = service.InterceptionState()
		}
		state := "inactive"
		if active {
			state = "shadow-loopback"
			if a.Service != nil {
				state = "independent-dns"
			}
		}
		respondJSON(w, 200, map[string]any{"component": "dns-router", "status": state, "dns_listener": active, "dns_interception": interception, "installed_dns_manager_required": false, "config_revision": rev, "rules": len(cfg.Rules), "upstreams": len(cfg.Upstreams), "saved_dns_policy": SavedFeaturesE09(cfg), "time": time.Now().UTC().Format(time.RFC3339)})
	})
	mux.HandleFunc("/v1/shadow/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		if a.Lifecycle != nil {
			status := a.Lifecycle.Status()
			var stats any = nil
			if f := a.Lifecycle.Forwarder(); f != nil {
				stats = f.Stats()
			}
			respondJSON(w, 200, map[string]any{"lifecycle": status, "stats": stats, "interception": false})
			return
		}
		if a.Shadow == nil {
			respondJSON(w, 200, map[string]any{"active": false, "interception": false})
			return
		}
		respondJSON(w, 200, map[string]any{"active": a.Shadow.Active(), "interception": false, "stats": a.Shadow.Stats()})
	})
	mux.HandleFunc("/v1/keenetic/native-dns", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		respondJSON(w, http.StatusOK, ReadOnlyNativeDNSInventoryP82("/var"))
	})
	// P8.7: deliberate, read-only policy metadata query. No DNS requests.
	mux.HandleFunc("/v1/keenetic/native-policies", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		respondJSON(w, http.StatusOK, ReadOnlyNativePoliciesP87(r.Context()))
	})
	// P8.7: ONE explicit DNS probe, restricted to a freshly inventoried loopback
	// endpoint. No ndmc setters, no bulk scan, no background DNS traffic.
	mux.HandleFunc("/v1/keenetic/native-dns/probe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		instance, hint := r.URL.Query().Get("instance"), r.URL.Query().Get("hint")
		if (instance != "System" && !nativeInstanceP83.MatchString(instance)) || !nativeHintP83.MatchString(hint) {
			fail(w, http.StatusBadRequest, errors.New("invalid native DNS probe selector"))
			return
		}
		respondJSON(w, http.StatusOK, ProbeNativeDNSP87(r.Context(), ReadOnlyNativeDNSInventoryP82("/var"), instance, hint))
	})
	// P9.0: explicit TLS handshake using a literal public IP and normal CA validation.
	// Returns only public peer certificate metadata; never modifies trust or DNS.
	mux.HandleFunc("/v1/certificates/lookup", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !requireMutation(w, r, "certificate-lookup") {
			return
		}
		var req DNSLookupRequestP91
		if err := decodeBody(r, &req, 2048); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		out, err := LookupDNSServerP91(r.Context(), req)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, err)
			return
		}
		respondJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("/v1/certificates/inspect", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !requireMutation(w, r, "certificate-inspect") {
			return
		}
		var req CertificateInspectRequestP90
		if err := decodeBody(r, &req, 2048); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		cert, err := InspectCertificateP90(r.Context(), req)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, err)
			return
		}
		respondJSON(w, http.StatusOK, cert)
	})
	mux.HandleFunc("/v1/keenetic/native-bridge/preview", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		cfg, _, err := a.Store.Load()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		inventory := ReadOnlyNativeDNSInventoryP82("/var")
		respondJSON(w, http.StatusOK, BuildNativeBridgePreviewP83(cfg, inventory))
	})
	// P8.5: passive capability/selection status; no DNS probes, ndmc calls or mutations.
	mux.HandleFunc("/v1/keenetic/native-bridge/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		cfg, _, err := a.Store.Load()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		capability, active, listener := false, false, ""
		if a.Lifecycle != nil {
			status := a.Lifecycle.Status()
			capability, active, listener = a.Lifecycle.opts.NativeBridge, status.Active, status.Listen
		}
		respondJSON(w, http.StatusOK, BuildNativeBridgeReadinessP85(cfg, ReadOnlyNativeDNSInventoryP82("/var"), capability, active, listener))
	})
	mux.HandleFunc("/v1/upstreams/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		cfg, rev, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		ids := make([]string, 0, len(cfg.Upstreams))
		for _, u := range cfg.Upstreams {
			ids = append(ids, u.ID)
		}
		var usage any = map[string]UpstreamStats{}
		if a.Shadow != nil {
			usage = a.Shadow.Stats().Upstreams
		}
		if a.Lifecycle != nil {
			if f := a.Lifecycle.Forwarder(); f != nil {
				usage = f.Stats().Upstreams
			}
		}
		respondJSON(w, 200, map[string]any{"upstream_ids": ids, "stats": usage, "revision": rev, "passive_only": true, "probe_network": false, "measurement_endpoint": "/v1/upstreams/probe", "dns_interception": false})
	})
	mux.HandleFunc("/v1/upstreams/probe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		cfg, _, err := a.Store.Load()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" {
			name = "example.com"
		}
		qtype := uint16(1)
		switch strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("type"))) {
		case "", "A":
		case "AAAA":
			qtype = 28
		case "PTR":
			qtype = 12
		default:
			fail(w, http.StatusBadRequest, errors.New("unsupported DNS probe type"))
			return
		}
		var forwarder *ShadowForwarder
		if a.Lifecycle != nil {
			forwarder = a.Lifecycle.Forwarder()
		}
		if forwarder == nil {
			forwarder = a.Shadow
		}
		if forwarder == nil || !forwarder.Active() {
			fail(w, http.StatusServiceUnavailable, errors.New("DNS listener is not active"))
			return
		}
		var upstreams []Upstream
		for _, u := range cfg.Upstreams {
			if id == "" || u.ID == id {
				upstreams = append(upstreams, u)
			}
		}
		if id != "" && len(upstreams) == 0 {
			fail(w, http.StatusNotFound, errors.New("upstream not found"))
			return
		}
		results := make([]UpstreamProbeResult, 0, len(upstreams))
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		for _, u := range upstreams {
			results = append(results, probeUpstream(ctx, forwarder, u, name, qtype))
		}
		typeName := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("type")))
		if typeName == "" {
			typeName = "A"
		}
		respondJSON(w, http.StatusOK, map[string]any{"query": name, "type": typeName, "results": results, "measured": true})
	})
	// Runtime mutations are opt-in, revision-pinned, and affect loopback only.
	mux.HandleFunc("/v1/shadow/control", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if a.Lifecycle == nil {
			fail(w, 503, errors.New("manual lifecycle is unavailable"))
			return
		}
		var req struct {
			Operation string `json:"operation"`
		}
		if !requireMutation(w, r, "shadow-control") {
			return
		}
		if err := decodeBody(r, &req, 1024); err != nil {
			fail(w, 400, err)
			return
		}
		expected := strings.Trim(r.Header.Get("If-Match"), "\"")
		if req.Operation != "stop" && expected == "" {
			fail(w, 428, errors.New("If-Match required"))
			return
		}
		// A durable owner must never lose its forwarder through API stop/apply.
		// Disable owned zones transactionally first, then stop the listener.
		if (req.Operation == "stop" || req.Operation == "apply") && a.DurableO2 != nil && a.LedgerO != nil {
			owned, _, ledgerErr := a.LedgerO.Load()
			if ledgerErr != nil {
				fail(w, 409, ledgerErr)
				return
			}
			if owned != nil {
				fail(w, 409, errors.New("disable managed DNS ownership before changing the forwarder"))
				return
			}
		}
		var err error
		outcome := ""
		switch req.Operation {
		case "start":
			err = a.Lifecycle.Start(expected)
			if err == nil && a.LifetimeEnabled && a.LedgerO != nil {
				if a.LifetimeArmed {
					// A stopped listener must never borrow the previous guard.
					_ = a.Lifecycle.Stop()
					err = errors.New("previous lifetime guard still armed")
				} else {
					guardCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
					_, armErr := ArmLifetimeO3B(guardCtx, a.LedgerO, a.Lifecycle)
					cancel()
					if armErr != nil {
						_ = a.Lifecycle.Stop()
						err = fmt.Errorf("lifetime guard not armed: %w", armErr)
					} else {
						a.LifetimeArmed = true
					}
				}
			}
			outcome = "started"
		case "stop":
			err = a.Lifecycle.Stop()
			if err == nil {
				a.LifetimeArmed = false
			}
			outcome = "stopped"
		case "apply":
			outcome, err = a.Lifecycle.Apply(expected)
		default:
			fail(w, 400, errors.New("invalid lifecycle operation"))
			return
		}
		if err != nil {
			code := 400
			if errors.Is(err, ErrStale) {
				code = 409
			}
			if errors.Is(err, ErrAlreadyActive) || errors.Is(err, ErrInactive) {
				code = 409
			}
			respondJSON(w, code, map[string]any{"error": err.Error(), "outcome": outcome, "lifecycle": a.Lifecycle.Status(), "interception": false})
			return
		}
		respondJSON(w, 200, map[string]any{"outcome": outcome, "lifecycle": a.Lifecycle.Status(), "interception": false})
	})
	// explicit one-shot multi-zone trial; read-only prepare, followed
	// by a separately confirmed CAS+token trial. A trial ALWAYS rolls back.
	for _, spec := range []struct{ path, action, operation string }{
		{"/v1/keenetic/domain-managed/prepare", "managed-prepare", "prepare"},
		{"/v1/keenetic/domain-managed/trial", "managed-trial", "trial"},
	} {
		spec := spec
		mux.HandleFunc(spec.path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				w.WriteHeader(405)
				return
			}
			if !requireMutation(w, r, spec.action) {
				return
			}
			if a.ManagedN == nil {
				fail(w, 503, errors.New("DPR2-N managed trial is disabled"))
				return
			}
			var req struct {
				Operation string `json:"operation"`
				Token     string `json:"token,omitempty"`
			}
			if err := decodeBody(r, &req, 1024); err != nil {
				fail(w, 400, err)
				return
			}
			if req.Operation != spec.operation {
				fail(w, 400, errors.New("invalid managed operation"))
				return
			}
			rev := strings.Trim(r.Header.Get("If-Match"), "\"")
			if rev == "" {
				fail(w, 428, errors.New("If-Match required"))
				return
			}
			if spec.operation == "prepare" {
				result, err := a.ManagedN.Prepare(r.Context(), rev)
				if err != nil {
					code := 422
					if errors.Is(err, ErrStale) {
						code = 409
					}
					fail(w, code, err)
					return
				}
				respondJSON(w, 200, result)
				return
			}
			result, err := a.ManagedN.Run(r.Context(), rev, req.Token)
			if err != nil {
				code := 422
				if errors.Is(err, ErrStale) || errors.Is(err, ErrManagedTokenN) {
					code = 409
				}
				respondJSON(w, code, map[string]any{"error": err.Error(), "trial": result})
				return
			}
			respondJSON(w, 200, result)
		})
	}
	// explicit one-shot laboratory-only ndmc transaction. It always
	// removes its test zone before returning, with an independent watchdog.
	mux.HandleFunc("/v1/keenetic/domain-trial", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if !requireMutation(w, r, "ndmc-trial") {
			return
		}
		if a.TrialM == nil {
			fail(w, http.StatusServiceUnavailable, errors.New("experimental ndmc transaction capability disabled"))
			return
		}
		var req struct {
			Operation string `json:"operation"`
		}
		if err := decodeBody(r, &req, 1024); err != nil {
			fail(w, 400, err)
			return
		}
		if req.Operation != "trial" {
			fail(w, 400, errors.New("only bounded trial supported"))
			return
		}
		expected := strings.Trim(r.Header.Get("If-Match"), "\"")
		if expected == "" {
			fail(w, 428, errors.New("If-Match required"))
			return
		}
		result, err := a.TrialM.Run(r.Context(), expected)
		if err != nil {
			code := 422
			if errors.Is(err, ErrStale) {
				code = 409
			}
			respondJSON(w, code, map[string]any{"error": err.Error(), "trial": result})
			return
		}
		respondJSON(w, 200, result)
	})
	// read-only ledger reconciliation. Never adopts, starts or
	// deletes DNS zones. No persistent apply endpoint exists at this stage.
	mux.HandleFunc("/v1/keenetic/managed-ownership/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if a.LedgerO == nil {
			fail(w, http.StatusServiceUnavailable, errors.New("ownership ledger unavailable"))
			return
		}
		var executor NDMCExecutorM
		if a.ManagedN != nil {
			executor = a.ManagedN.Executor
		} else if a.DurableO2 != nil {
			executor = a.DurableO2.Executor
		}
		_, currentRevision, err := a.Store.Load()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		status, err := InspectManagedOwnershipO(r.Context(), a.LedgerO, executor, currentRevision)
		if err != nil {
			fail(w, http.StatusConflict, err)
			return
		}
		respondJSON(w, http.StatusOK, status)
	})
	// persistent DNS writes are unavailable unless the laboratory-only
	// command-line opt-in capability explicitly instantiated DurableO2.
	mux.HandleFunc("/v1/keenetic/durable/prepare", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if !requireMutation(w, r, "durable-prepare") {
			return
		}
		if a.DurableO2 == nil {
			fail(w, 503, errors.New("persistent capability disabled"))
			return
		}
		var req struct {
			Operation string `json:"operation"`
		}
		if err := decodeBody(r, &req, 1024); err != nil {
			fail(w, 400, err)
			return
		}
		if req.Operation != "prepare" {
			fail(w, 400, errors.New("invalid durable prepare operation"))
			return
		}
		rev := strings.Trim(r.Header.Get("If-Match"), "\"")
		if rev == "" {
			fail(w, 428, errors.New("If-Match required"))
			return
		}
		plan, err := a.DurableO2.Prepare(r.Context(), rev)
		if err != nil {
			code := 422
			if errors.Is(err, ErrStale) {
				code = 409
			}
			fail(w, code, err)
			return
		}
		respondJSON(w, 200, plan)
	})
	mux.HandleFunc("/v1/keenetic/durable/apply", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if !requireMutation(w, r, "durable-apply") {
			return
		}
		if a.DurableO2 == nil {
			fail(w, 503, errors.New("persistent capability disabled"))
			return
		}
		var req struct {
			Token string `json:"token"`
		}
		if err := decodeBody(r, &req, 1024); err != nil {
			fail(w, 400, err)
			return
		}
		rev := strings.Trim(r.Header.Get("If-Match"), "\"")
		if rev == "" {
			fail(w, 428, errors.New("If-Match required"))
			return
		}
		result, err := a.DurableO2.Apply(r.Context(), rev, req.Token)
		if err != nil {
			code := 422
			if errors.Is(err, ErrStale) || errors.Is(err, ErrManagedTokenN) {
				code = 409
			}
			respondJSON(w, code, map[string]any{"error": err.Error(), "result": result})
			return
		}
		respondJSON(w, 200, result)
	})
	mux.HandleFunc("/v1/keenetic/durable/disable", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if !requireMutation(w, r, "durable-disable") {
			return
		}
		if a.DurableO2 == nil {
			fail(w, 503, errors.New("persistent capability disabled"))
			return
		}
		var req struct {
			Operation string `json:"operation"`
		}
		if err := decodeBody(r, &req, 1024); err != nil {
			fail(w, 400, err)
			return
		}
		if req.Operation != "disable" {
			fail(w, 400, errors.New("invalid disable operation"))
			return
		}
		rev := strings.Trim(r.Header.Get("If-Match"), "\"")
		ledgerSHA := strings.TrimSpace(r.Header.Get("X-RouterForge-Ledger-Match"))
		if rev == "" || ledgerSHA == "" {
			fail(w, 428, errors.New("If-Match and ledger revision required"))
			return
		}
		result, err := a.DurableO2.Disable(r.Context(), rev, ledgerSHA)
		if err != nil {
			code := 422
			if errors.Is(err, ErrStale) {
				code = 409
			}
			respondJSON(w, code, map[string]any{"error": err.Error(), "result": result})
			return
		}
		respondJSON(w, 200, result)
	})
	// read-only startup reconciliation status. Startup recovery is
	// available ONLY when the CLI explicitly enables the O3 capability.
	mux.HandleFunc("/v1/keenetic/startup/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		if a.StartupO3 == nil {
			fail(w, http.StatusServiceUnavailable, errors.New("startup recovery capability disabled"))
			return
		}
		status, err := a.StartupO3.Inspect(r.Context())
		if err != nil {
			respondJSON(w, http.StatusConflict, status)
			return
		}
		respondJSON(w, http.StatusOK, status)
	})
	// no side effects; uses only the CAS-persisted policy snapshot.
	mux.HandleFunc("/v1/keenetic/domain-plan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		cfg, rev, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		w.Header().Set("ETag", fmt.Sprintf("%q", rev))
		respondJSON(w, 200, map[string]any{"revision": rev, "plan": BuildDomainSplitPlanL(cfg), "runtime_changed": false, "ndmc_invoked": false})
	})
	// offline coverage by default; opt-in native inventory is an
	// explicit read-only 'show ip name-server'. No command accepts user input.
	mux.HandleFunc("/v1/keenetic/ingress-audit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		live := r.URL.Query().Get("live")
		if live != "" && live != "0" && live != "1" {
			fail(w, http.StatusBadRequest, errors.New("live must be 0 or 1"))
			return
		}
		cfg, rev, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		var snapshot string
		if live == "1" {
			ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
			defer cancel()
			snapshot, err = trialSnapshotM(ctx, NewRealNDMCM())
			if err != nil {
				fail(w, http.StatusBadGateway, fmt.Errorf("read-only native inventory: %w", err))
				return
			}
		}
		report := BuildNativeIngressAuditP7(cfg, snapshot)
		report.NDMCInvoked = live == "1" // read-only show, never a mutation
		w.Header().Set("ETag", fmt.Sprintf("%q", rev))
		respondJSON(w, http.StatusOK, map[string]any{"revision": rev, "audit": report, "runtime_changed": false, "dns_writes": false})
	})
	mux.HandleFunc("/v1/runtime/resources", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		respondJSON(w, 200, map[string]any{"resources": CurrentResourceSnapshot(), "passive_only": true})
	})
	// DPR2-G offline-only evidence assessment: never writes the report, never
	// changes DNS Proxy, and never elevates an observation to approval.
	mux.HandleFunc("/v1/keenetic/assess-hardware", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !requireMutation(w, r, "assess-hardware-readonly") {
			return
		}
		var request struct {
			Evidence string `json:"evidence"`
		}
		if err := decodeBody(r, &request, maxHardwareEvidenceBytes); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		assessment, err := ParseHardwareReadOnlyEvidence(request.Evidence)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		respondJSON(w, http.StatusOK, assessment)
	})
	mux.HandleFunc("/v1/keenetic/rehearsal", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		scenario := r.URL.Query().Get("failure")
		if scenario == "" {
			scenario = "verify"
		}
		result := RehearseKeeneticTransaction(scenario)
		if result.State == "INVALID_SCENARIO" {
			fail(w, http.StatusBadRequest, errors.New("invalid simulated failure scenario"))
			return
		}
		respondJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("/v1/keenetic/integration-plan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		respondJSON(w, http.StatusOK, BuildKeeneticIntegrationPlan(ReadOnlyKeeneticDiscovery()))
	})
	mux.HandleFunc("/v1/hardware/evidence", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		discovery := ReadOnlyKeeneticDiscovery()
		respondJSON(w, http.StatusOK, map[string]any{
			"mode": "read-only", "resources": CurrentResourceSnapshot(),
			"keenetic": discovery, "integration": BuildKeeneticIntegrationPlan(discovery),
			"changes_applied": false, "hardware_accepted": false,
		})
	})
	mux.HandleFunc("/v1/keenetic/discovery", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		respondJSON(w, 200, ReadOnlyKeeneticDiscovery())
	})
	a.registerRecoveryPolicy(mux)
	mux.HandleFunc("/v1/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			cfg, rev, err := a.Store.Load()
			if err != nil {
				fail(w, 500, err)
				return
			}
			w.Header().Set("ETag", fmt.Sprintf("%q", rev))
			respondJSON(w, 200, map[string]any{"config": cfg, "revision": rev, "active": a.Lifecycle != nil && a.Lifecycle.Status().Active})
		case http.MethodPut:
			if a.DurableO2 != nil && a.LedgerO != nil {
				owned, _, ledgerErr := a.LedgerO.Load()
				if ledgerErr != nil {
					fail(w, 409, ledgerErr)
					return
				}
				if owned != nil {
					fail(w, 409, errors.New("disable managed DNS ownership before replacing policy"))
					return
				}
			}
			if !requireMutation(w, r, "save") {
				return
			}
			var cfg Config
			if err := decodeBody(r, &cfg, maxAPIBytes); err != nil {
				fail(w, 400, err)
				return
			}
			expected := strings.Trim(r.Header.Get("If-Match"), "\"")
			if expected == "" {
				fail(w, 428, errors.New("If-Match required"))
				return
			}
			rev, err := a.Store.Save(cfg, expected)
			if errors.Is(err, ErrStale) {
				fail(w, 409, err)
				return
			}
			if err != nil {
				fail(w, 400, err)
				return
			}
			w.Header().Set("ETag", fmt.Sprintf("%q", rev))
			respondJSON(w, 200, map[string]any{"revision": rev, "active": false, "saved": true})
		default:
			w.Header().Set("Allow", "GET, PUT")
			w.WriteHeader(405)
		}
	})
	mux.HandleFunc("/v1/evaluate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if !requireMutation(w, r, "evaluate") {
			return
		}
		var req struct {
			Domain string `json:"domain"`
		}
		if err := decodeBody(r, &req, 4096); err != nil {
			fail(w, 400, err)
			return
		}
		cfg, _, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		e, err := Compile(cfg)
		if err != nil {
			fail(w, 500, err)
			return
		}
		result, err := e.Evaluate(req.Domain)
		if err != nil {
			fail(w, 400, err)
			return
		}
		respondJSON(w, 200, map[string]any{"decision": result, "dry_run": true})
	})
	// read-only source preview with explicit, guarded HTTPS fetching.
	mux.HandleFunc("/v1/lists/preview", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !requireMutation(w, r, "lists-preview") {
			return
		}
		var req ManagedListRequest
		if err := decodeBody(r, &req, 2<<20); err != nil {
			fail(w, 400, err)
			return
		}
		cfg, rev, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		if req.List.Kind == "url" {
			req.Text, err = FetchManagedListText(r.Context(), req.List.URL)
			if err != nil {
				fail(w, 422, err)
				return
			}
		}
		req.List.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		preview, err := PreviewManagedList(cfg, req)
		if err != nil {
			fail(w, 422, err)
			return
		}
		respondJSON(w, 200, map[string]any{"preview": preview, "base_revision": rev, "saved": false, "runtime_applied": false})
	})
	mux.HandleFunc("/v1/lists/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		cfg, _, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		respondJSON(w, 200, ManagedListUpdateStatus(cfg))
	})
	mux.HandleFunc("/v1/import-preview", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		if !requireMutation(w, r, "import-preview") {
			return
		}
		var req ImportRequest
		if err := decodeBody(r, &req, 2<<20); err != nil {
			fail(w, 400, err)
			return
		}
		cfg, rev, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		p, err := PreviewImport(cfg, req)
		if err != nil {
			fail(w, 400, err)
			return
		}
		respondJSON(w, 200, map[string]any{"preview": p, "base_revision": rev, "saved": false})
	})
	mux.HandleFunc("/v1/export", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(405)
			return
		}
		cfg, _, err := a.Store.Load()
		if err != nil {
			fail(w, 500, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=routerforge-dns-router.json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(ExportContent(cfg))
	})
	serveUI := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(405)
			return
		}
		name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/v1"), "/ui/")
		if name == "" {
			name = "index.html"
		}
		// The independent DEV Lite frontend references optional CSS assets.
		// Permit them only when the installed index actually references them;
		// experimental Runtime and stale upgrade leftovers remain denied.
		liteCSS := name == "dns-workspace.css" || name == "dns-settings.css" || name == "routerforge-dns-router-svelte5.css"
		if name != "index.html" && name != "svelte-mode.js" && name != "module.css" && !liteCSS {
			http.NotFound(w, r)
			return
		}
		if a.UI == "" {
			http.NotFound(w, r)
			return
		}
		if liteCSS {
			index, err := os.ReadFile(filepath.Join(a.UI, "index.html"))
			if err != nil || !strings.Contains(string(index), `href="`+name+`"`) {
				http.NotFound(w, r)
				return
			}
		}
		f, err := os.Open(filepath.Join(a.UI, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		switch name {
		case "index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		case "svelte-mode.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case "module.css", "dns-workspace.css", "dns-settings.css", "routerforge-dns-router-svelte5.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		}
		_, _ = io.Copy(w, f)
	}
	mux.HandleFunc("/ui/", serveUI)
	mux.HandleFunc("/v1/ui/", serveUI)
	return mux
}

// Package main implements the read-only first stage of the Server Module.
package main

import (
	"encoding/json"
	"net/http"
	"sort"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

var version = "dev"

type catalogueReader interface {
	Get() (contract.State, error)
}

type device struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Kind        string       `json:"kind"`
	Tags        []string     `json:"tags"`
	Enabled     bool         `json:"enabled"`
	Revision    int64        `json:"revision"`
	Connections []connection `json:"connections"`
}
type connection struct {
	ID                   string `json:"id"`
	DeviceID             string `json:"-"`
	Protocol             string `json:"protocol"`
	AdapterID            string `json:"adapterId"`
	Transport            string `json:"transport"`
	Purpose              string `json:"purpose"`
	Enabled              bool   `json:"enabled"`
	ManagementConfigured bool   `json:"managementConfigured,omitempty"`
	UnifiedToken         bool   `json:"unifiedToken,omitempty"`
	CredentialConfigured bool   `json:"credentialConfigured,omitempty"`
	SSHTrust             string `json:"sshTrust,omitempty"`
	SSHProfile           string `json:"sshProfile,omitempty"`
}
type response struct {
	SchemaVersion int      `json:"schemaVersion"`
	Generation    int64    `json:"generation"`
	Devices       []device `json:"devices"`
}

// Only project safe metadata from the existing validated Core store. No endpoint,
// credential reference, raw catalogue, history, or policy contents cross the API.
func project(s contract.State) (response, error) {
	var raw struct {
		Devices     []device `json:"devices"`
		Connections []struct {
			ID        string `json:"id"`
			DeviceID  string `json:"deviceId"`
			Protocol  string `json:"protocol"`
			AdapterID string `json:"adapterId"`
			Transport string `json:"transport"`
			Purpose   string `json:"purpose"`
			Enabled   bool   `json:"enabled"`
		} `json:"connections"`
	}
	if err := contract.ValidateCatalog(s.Current.Catalog); err != nil {
		return response{}, err
	}
	if err := json.Unmarshal(s.Current.Catalog, &raw); err != nil {
		return response{}, err
	}
	out := response{1, s.Current.Generation, make([]device, 0, len(raw.Devices))}
	byDevice := make(map[string][]connection)
	for _, c := range raw.Connections {
		byDevice[c.DeviceID] = append(byDevice[c.DeviceID], connection{ID: c.ID, DeviceID: c.DeviceID, Protocol: c.Protocol, AdapterID: c.AdapterID, Transport: c.Transport, Purpose: c.Purpose, Enabled: c.Enabled})
	}
	for _, d := range raw.Devices {
		d.Connections = append([]connection{}, byDevice[d.ID]...)
		if d.Tags == nil {
			d.Tags = []string{}
		}
		sort.Slice(d.Connections, func(i, j int) bool { return d.Connections[i].ID < d.Connections[j].ID })
		out.Devices = append(out.Devices, d)
	}
	sort.Slice(out.Devices, func(i, j int) bool {
		if out.Devices[i].Name == out.Devices[j].Name {
			return out.Devices[i].ID < out.Devices[j].ID
		}
		return out.Devices[i].Name < out.Devices[j].Name
	})
	return out, nil
}

func reply(w http.ResponseWriter, r *http.Request, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func handler(store catalogueReader, monitors ...*monitor) http.Handler {
	var m *monitor
	if len(monitors) == 1 {
		m = monitors[0]
	}
	var trust *hostTrust
	if m != nil {
		if m.doctor == nil {
			trust = newHostTrust()
			m.doctor = newDoctor(doctorConfigPath, trust)
		} else {
			trust = m.doctor.trust
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m != nil && r.Method == http.MethodGet && nativeMode(r.URL.EscapedPath()) != "" {
			m.managementNative(store, w, r)
			return
		}
		if m != nil && r.Method == http.MethodPost && (r.URL.EscapedPath() == "/v1/management-download" || r.URL.EscapedPath() == "/v1/management-import") {
			m.managementArchive(store, w, r)
			return
		}
		if m != nil && r.Method == http.MethodPost && r.URL.RawQuery == "" && !r.URL.ForceQuery {
			switch r.URL.EscapedPath() {
			case "/v1/management-credential":
				m.managementCredential(store, w, r)
				return
			case "/v1/management-backup":
				m.managementBackup(store, w, r)
				return
			}
		}
		if r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/network-doctor" && r.URL.RawQuery == "" && !r.URL.ForceQuery && m != nil && m.doctor != nil {
			m.doctor.action(store, w, r)
			return
		}
		if trust != nil && ((r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/backup/download") || (r.Method == http.MethodGet && (r.URL.EscapedPath() == "/v1/terminal/ws" || r.URL.EscapedPath() == "/v1/sftp/ws" || r.URL.EscapedPath() == "/v1/proxy/ws" || r.URL.EscapedPath() == "/v1/backup/ws" || r.URL.EscapedPath() == "/v1/backup-credentials/ws"))) {
			m.remoteTerminal(trust, store, w, r)
			return
		}
		if r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/manual-check" && r.URL.RawQuery == "" && !r.URL.ForceQuery && trust != nil {
			m.manualCheck(trust, store, w, r)
			return
		}
		if r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/ssh-credential" && r.URL.RawQuery == "" && !r.URL.ForceQuery && trust != nil {
			m.credentials.sshAction(trust, store, w, r)
			return
		}
		if r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/ssh-host-trust" && r.URL.RawQuery == "" && !r.URL.ForceQuery && trust != nil {
			trust.action(store, w, r)
			return
		}
		if r.URL.Path == "/v1/rfs-credential" && r.Method == http.MethodPost && r.URL.RawQuery == "" && m != nil {
			m.credentialAction(store, w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			reply(w, r, 405, map[string]string{"error": "METHOD_NOT_ALLOWED"})
			return
		}
		if r.URL.RawQuery != "" {
			reply(w, r, 400, map[string]string{"error": "QUERY_NOT_SUPPORTED"})
			return
		}
		switch r.URL.Path {
		case "/v1/manifest":
			reply(w, r, 200, map[string]any{"schema_version": 1, "id": "server-manager", "version": version, "api_version": 1, "ui_entry": "/api/modules/server-manager/ui/index.html", "mode": "catalog-read-only", "lifecycle_version": 2})
		case "/v1/health":
			reply(w, r, 200, map[string]any{"schema_version": 1, "api_version": 1, "id": "server-manager", "version": version, "status": "ok", "mode": "catalog-read-only", "monitoring": m != nil, "polling_enabled": m != nil && pollingEnabled(), "ssh": trust != nil, "ssh_terminal": trust != nil, "sftp": trust != nil, "reverse_proxy": trust != nil, "backup_engine": trust != nil, "ssh_host_trust": trust != nil, "ssh_credentials": trust != nil, "rfs_api": m != nil, "rfs_management": m != nil, "rfs_native_tools": m != nil, "manual_checks": m != nil, "distributed_doctor": m != nil && m.doctor != nil, "doctor_notifications": m != nil && m.doctor != nil})
		case "/v1/checks":
			if m == nil {
				reply(w, r, 503, map[string]string{"error": "MONITOR_UNAVAILABLE"})
				return
			}
			s, err := store.Get()
			if err != nil {
				reply(w, r, 503, map[string]string{"error": "CATALOG_UNAVAILABLE"})
				return
			}
			if !pollingEnabled() {
				m.clear()
			}
			checks := m.snapshot(s.Current.ETag)
			checks["generation"] = s.Current.Generation
			reply(w, r, 200, checks)
		case "/v1/devices":
			s, err := store.Get()
			if err != nil {
				reply(w, r, 503, map[string]string{"error": "CATALOG_UNAVAILABLE"})
				return
			}
			p, err := project(s)
			if err != nil {
				reply(w, r, 503, map[string]string{"error": "CATALOG_UNAVAILABLE"})
				return
			}
			if m != nil {
				for i := range p.Devices {
					for j := range p.Devices[i].Connections {
						c := &p.Devices[i].Connections[j]
						if trust != nil {
							trust.summary(m.credentials, s, c)
						}
						if c.AdapterID == "rfs-api" {
							c.CredentialConfigured = m.configured(s, c.ID)
							c.ManagementConfigured = m.managementConfigured(s, c.ID)
							if b, ok := connectionBinding(s, c.ID); ok {
								c.UnifiedToken = m.unifiedConfigured(b)
							}
						}
					}
				}
			}
			reply(w, r, 200, p)
		default:
			reply(w, r, 404, map[string]string{"error": "NOT_FOUND"})
		}
	})
}

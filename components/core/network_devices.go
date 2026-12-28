package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
)

const networkDevicesPath = "/opt/etc/routerforge/network-devices.json"
const networkDevicesLimit = 256 << 10

type networkDevice struct {
	ID            string            `json:"id"`
	Name          string            `json:"name,omitempty"`
	Kind          string            `json:"kind"`
	MAC           string            `json:"mac,omitempty"`
	IPv4          []string          `json:"ipv4,omitempty"`
	IPv6          []string          `json:"ipv6,omitempty"`
	Segment       string            `json:"segment,omitempty"`
	State         string            `json:"state"`
	Source        []string          `json:"source,omitempty"`
	LastSeen      time.Time         `json:"last_seen"`
	Management    string            `json:"management"`
	Capabilities  []string          `json:"capabilities,omitempty"`
	MeshParent    string            `json:"mesh_parent,omitempty"`
	Backhaul      string            `json:"backhaul,omitempty"`
	Adapter       string            `json:"adapter,omitempty"`
	Endpoint      string            `json:"endpoint,omitempty"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	AuthState     string            `json:"auth_state,omitempty"`
	MeshAPs       []meshAccessPoint `json:"mesh_access_points,omitempty"`
	Metrics       map[string]any    `json:"metrics,omitempty"`
}

type meshAccessPoint struct {
	ID           string   `json:"id"`
	Name         string   `json:"name,omitempty"`
	Model        string   `json:"model,omitempty"`
	Firmware     string   `json:"firmware,omitempty"`
	State        string   `json:"state"`
	Backhaul     string   `json:"backhaul,omitempty"`
	Uplink       string   `json:"uplink,omitempty"`
	Clients      int      `json:"clients,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type networkDeviceDocument struct {
	SchemaVersion int             `json:"schema_version"`
	UpdatedAt     time.Time       `json:"updated_at"`
	Devices       []networkDevice `json:"devices"`
}

type networkDeviceRegistry struct {
	mu      sync.Mutex
	path    string
	devices map[string]networkDevice
}

func newNetworkDeviceRegistry(path string) *networkDeviceRegistry {
	r := &networkDeviceRegistry{path: path, devices: map[string]networkDevice{}}
	_ = r.load()
	return r
}

func (r *networkDeviceRegistry) load() error {
	raw, err := os.ReadFile(r.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || len(raw) > networkDevicesLimit {
		return errors.New("network device registry unavailable")
	}
	var doc networkDeviceDocument
	if json.Unmarshal(raw, &doc) != nil || doc.SchemaVersion != 1 || len(doc.Devices) > 1024 {
		return errors.New("invalid network device registry")
	}
	for _, d := range doc.Devices {
		if d.ID != "" {
			r.devices[d.ID] = d
		}
	}
	return nil
}

func (r *networkDeviceRegistry) saveLocked() error {
	doc := networkDeviceDocument{SchemaVersion: 1, UpdatedAt: time.Now().UTC()}
	for _, d := range r.devices {
		doc.Devices = append(doc.Devices, d)
	}
	sort.Slice(doc.Devices, func(i, j int) bool { return doc.Devices[i].ID < doc.Devices[j].ID })
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".network-devices-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(raw)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, r.path)
}

func stableDeviceID(mac, ip string) string {
	if mac != "" {
		return "mac:" + strings.ToLower(mac)
	}
	return "ip:" + ip
}

func discoverNetworkDevices(now time.Time) []networkDevice {
	found := map[string]networkDevice{}
	merge := func(ip, mac, segment, source string) {
		if net.ParseIP(ip) == nil {
			return
		}
		mac = strings.ToLower(strings.TrimSpace(mac))
		id := stableDeviceID(mac, ip)
		d := found[id]
		if d.ID == "" {
			d = networkDevice{ID: id, Kind: "unknown", State: "found", Management: "not_authorized", LastSeen: now}
		}
		if strings.Contains(ip, ":") {
			d.IPv6 = appendUnique(d.IPv6, ip)
		} else {
			d.IPv4 = appendUnique(d.IPv4, ip)
		}
		if mac != "" {
			d.MAC = mac
		}
		if segment != "" {
			d.Segment = segment
		}
		d.Source = appendUnique(d.Source, source)
		found[id] = d
	}
	if f, err := os.Open("/proc/net/arp"); err == nil {
		s := bufio.NewScanner(f)
		for s.Scan() {
			fields := strings.Fields(s.Text())
			if len(fields) >= 6 && fields[0] != "IP" {
				merge(fields[0], fields[3], fields[5], "arp")
			}
		}
		_ = f.Close()
	}
	if f, err := os.Open("/proc/net/ndisc_cache"); err == nil {
		s := bufio.NewScanner(f)
		for s.Scan() {
			fields := strings.Fields(s.Text())
			if len(fields) >= 3 {
				merge(fields[0], fields[1], fields[2], "ndp")
			}
		}
		_ = f.Close()
	}
	out := make([]networkDevice, 0, len(found))
	for _, d := range found {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func nativeMeshSnapshot(ctx context.Context) ([]meshAccessPoint, map[string]any, error) {
	// MWS is the native Keenetic/Netcraze mesh controller tree. The response is
	// intentionally kept bounded and parsed as evidence, never inferred from ARP.
	v, err := keeneticrci.RequestJSON(ctx, http.MethodGet, "/show/mws/member", nil)
	if err != nil {
		return nil, nil, err
	}
	return parseMeshSnapshot(v)
}

func parseMeshSnapshot(v any) ([]meshAccessPoint, map[string]any, error) {
	aps := make([]meshAccessPoint, 0, 16)
	var walk func(any)
	walk = func(x any) {
		switch v := x.(type) {
		case []any:
			for _, item := range v {
				walk(item)
			}
		case map[string]any:
			id, _ := v["id"].(string)
			if id == "" {
				id, _ = v["mac"].(string)
			}
			if id != "" {
				ap := meshAccessPoint{ID: id, State: "online"}
				ap.Name, _ = v["name"].(string)
				ap.Model, _ = v["model"].(string)
				ap.Firmware, _ = v["firmware"].(string)
				ap.Backhaul, _ = v["backhaul"].(string)
				ap.Uplink, _ = v["uplink"].(string)
				if n, ok := v["clients"].(float64); ok && n >= 0 && n <= 100000 {
					ap.Clients = int(n)
				}
				aps = append(aps, ap)
			}
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(v)
	unique := make(map[string]meshAccessPoint)
	for _, ap := range aps {
		unique[ap.ID] = ap
	}
	aps = aps[:0]
	for _, ap := range unique {
		aps = append(aps, ap)
	}
	sort.Slice(aps, func(i, j int) bool { return aps[i].ID < aps[j].ID })
	return aps, map[string]any{"source": "/show/mws/member", "observed_at": time.Now().UTC()}, nil
}

// Keenetic RCI can return HTTP 2xx while reporting a failed command in JSON.
// Treat explicit device-side failure markers as failures too.
func rciResultAccepted(v any) error {
	var walk func(any) error
	walk = func(x any) error {
		switch value := x.(type) {
		case []any:
			for _, item := range value {
				if err := walk(item); err != nil {
					return err
				}
			}
		case map[string]any:
			for key, item := range value {
				lk := strings.ToLower(key)
				if lk == "error" || lk == "errors" || lk == "failure" || lk == "failed" {
					if item != nil && item != false && item != "" {
						return errors.New("remote RCI reported failure")
					}
				}
				if lk == "status" || lk == "result" || lk == "state" {
					if s, ok := item.(string); ok {
						switch strings.ToLower(strings.TrimSpace(s)) {
						case "error", "failed", "failure", "denied", "invalid", "unsupported":
							return errors.New("remote RCI reported failure")
						}
					}
				}
				if err := walk(item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(v)
}

func nativeMeshAction(ctx context.Context, operation, id string) (any, error) {
	if operation != "add" && operation != "remove" && operation != "restart" {
		return nil, errors.New("unsupported mesh operation")
	}
	if id == "" || len(id) > 128 {
		return nil, errors.New("invalid access point")
	}
	var command any
	switch operation {
	case "add":
		command = map[string]any{"mws": map[string]any{"acquire": map[string]any{"id": id}}}
	case "remove":
		command = map[string]any{"no": map[string]any{"mws": map[string]any{"member": map[string]any{"id": id}}}}
	case "restart":
		return nil, errors.New("mesh restart is not a supported RCI operation")
	}
	return keeneticrci.RequestJSON(ctx, http.MethodPost, "/", command)
}

func appendUnique(items []string, values ...string) []string {
	for _, value := range values {
		found := false
		for _, x := range items {
			if x == value {
				found = true
				break
			}
		}
		if !found {
			items = append(items, value)
		}
	}
	return items
}

func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func networkDeviceJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func registerNetworkDeviceHandlers(mux *http.ServeMux, authorize func(*http.Request) bool) {
	r := newNetworkDeviceRegistry(networkDevicesPath)
	mux.HandleFunc("/api/network/devices", networkDeviceHandler(r, authorize))
}

func networkDeviceHandler(r *networkDeviceRegistry, authorize func(*http.Request) bool) http.HandlerFunc {
	h := func(w http.ResponseWriter, req *http.Request) {
		if authorize != nil && !authorize(req) {
			networkDeviceJSON(w, http.StatusForbidden, map[string]string{"error": "AUTH_REQUIRED"})
			return
		}
		path := strings.TrimPrefix(req.URL.Path, "/api/network/devices")
		switch {
		case req.Method == http.MethodGet && path == "":
			r.mu.Lock()
			items := make([]networkDevice, 0, len(r.devices))
			for _, d := range r.devices {
				items = append(items, d)
			}
			r.mu.Unlock()
			sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
			networkDeviceJSON(w, http.StatusOK, map[string]any{"schema_version": 1, "devices": items, "discovery": "manual_or_background_neighbor_read", "active_scan": false})
		case req.Method == http.MethodPost && path == "/discover":
			r.mu.Lock()
			for _, d := range discoverNetworkDevices(time.Now().UTC()) {
				old := r.devices[d.ID]
				if old.Name != "" {
					d.Name = old.Name
				}
				r.devices[d.ID] = d
			}
			// Native MWS discovery is a real RCI read. If the optional Keenetic
			// component is unavailable, retain neighbor discovery and report it.
			if aps, metrics, nativeErr := nativeMeshSnapshot(req.Context()); nativeErr == nil {
				d := r.devices["native:keenetic"]
				if d.ID == "" {
					d = networkDevice{ID: "native:keenetic", Kind: "mesh-controller"}
				}
				d.Adapter = "keenetic-rci"
				d.MeshAPs = aps
				d.State = "topology_observed"
				d.Management = "authorized"
				d.Capabilities = appendUnique(d.Capabilities, "mesh.read", "mesh.topology.read", "mesh.add", "mesh.remove")
				d.Metrics = metrics
				d.LastSeen = time.Now().UTC()
				d.Source = appendUnique(d.Source, "keenetic-rci")
				r.devices[d.ID] = d
			}
			items := make([]networkDevice, 0, len(r.devices))
			for _, d := range r.devices {
				items = append(items, d)
			}
			err := r.saveLocked()
			r.mu.Unlock()
			if err != nil {
				networkDeviceJSON(w, 500, map[string]string{"error": "REGISTRY_SAVE_FAILED"})
				return
			}
			networkDeviceJSON(w, http.StatusOK, map[string]any{"schema_version": 1, "devices": items, "discovery": "arp_ndp", "active_scan": false})
		case req.Method == http.MethodPost && path == "":
			var d networkDevice
			dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 8192))
			if dec.Decode(&d) != nil || d.ID == "" || len(d.ID) > 128 {
				networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_DEVICE"})
				return
			}
			d.State = "added"
			d.Management = "not_authorized"
			d.LastSeen = time.Now().UTC()
			r.mu.Lock()
			r.devices[d.ID] = d
			err := r.saveLocked()
			r.mu.Unlock()
			if err != nil {
				networkDeviceJSON(w, 500, map[string]string{"error": "REGISTRY_SAVE_FAILED"})
				return
			}
			networkDeviceJSON(w, 201, d)
		case req.Method == http.MethodPost && path == "/remote":
			var body struct {
				ID            string   `json:"id"`
				Name          string   `json:"name"`
				Endpoint      string   `json:"endpoint"`
				Adapter       string   `json:"adapter"`
				CredentialRef string   `json:"credential_ref"`
				Token         string   `json:"token"`
				Capabilities  []string `json:"capabilities"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, req.Body, 8192)).Decode(&body) != nil || body.ID == "" || body.Adapter == "" || body.CredentialRef == "" || !validNetworkEndpoint(body.Endpoint) {
				networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_REMOTE_DEVICE"})
				return
			}
			if body.Token != "" {
				if err := (keeneticrci.DefaultStore()).SaveNamed(body.CredentialRef, keeneticrci.Credential{Token: body.Token, Source: "manual"}); err != nil {
					networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_REMOTE_CREDENTIAL"})
					return
				}
			}
			d := networkDevice{ID: body.ID, Name: body.Name, Kind: "router", State: "added", Management: "capability_probe_pending", Adapter: body.Adapter, Endpoint: body.Endpoint, CredentialRef: body.CredentialRef, AuthState: "configured", Capabilities: body.Capabilities, LastSeen: time.Now().UTC(), Source: []string{"network-manager"}}
			r.mu.Lock()
			r.devices[d.ID] = d
			err := r.saveLocked()
			r.mu.Unlock()
			if err != nil {
				networkDeviceJSON(w, 500, map[string]string{"error": "REGISTRY_SAVE_FAILED"})
				return
			}
			networkDeviceJSON(w, 201, d)
		case req.Method == http.MethodPost && path == "/remote/probe":
			var body struct {
				ID string `json:"id"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, req.Body, 2048)).Decode(&body) != nil || body.ID == "" {
				networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_REMOTE_DEVICE"})
				return
			}
			r.mu.Lock()
			d, ok := r.devices[body.ID]
			r.mu.Unlock()
			if !ok || d.Endpoint == "" {
				networkDeviceJSON(w, 404, map[string]string{"error": "DEVICE_NOT_FOUND"})
				return
			}
			var state string
			var metrics map[string]any
			var err error
			if d.Adapter == "keenetic-rci" || d.Adapter == "rci" {
				code, data, e := remoteRequest(req.Context(), d, http.MethodGet, "/rci/show/version", nil)
				if code == 401 || code == 403 {
					state = "authorization_required"
				} else if e != nil {
					err = e
					state = "unavailable"
				} else if code >= 200 && code < 300 {
					state = "reachable"
					metrics = data
				} else {
					state = "unavailable"
				}
			} else if d.Adapter == "routerforge-core" {
				code, data, e := remoteRequest(req.Context(), d, http.MethodGet, "/api/native-gateway/v1/interfaces", nil)
				if code == 401 || code == 403 {
					state = "authorization_required"
				} else if e != nil {
					err = e
					state = "unavailable"
				} else if code >= 200 && code < 300 {
					state = "reachable"
					metrics = data
				} else {
					state = "unavailable"
				}
			} else {
				state, metrics, err = probeRemoteEndpoint(req.Context(), d)
			}
			d.AuthState = state
			d.State = state
			d.Metrics = metrics
			d.LastSeen = time.Now().UTC()
			if err != nil {
				d.Management = "unavailable"
			} else if state == "reachable" {
				d.Management = "connected"
			} else {
				d.Management = state
			}
			r.mu.Lock()
			r.devices[d.ID] = d
			saveErr := r.saveLocked()
			r.mu.Unlock()
			if saveErr != nil {
				networkDeviceJSON(w, 500, map[string]string{"error": "REGISTRY_SAVE_FAILED"})
				return
			}
			networkDeviceJSON(w, 200, d)
		case req.Method == http.MethodPost && path == "/mesh/import":
			var body struct {
				DeviceID            string            `json:"device_id"`
				Adapter             string            `json:"adapter"`
				AccessPoints        []meshAccessPoint `json:"access_points"`
				SupportedOperations []string          `json:"supported_operations"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, req.Body, 32768)).Decode(&body) != nil || body.DeviceID == "" || body.Adapter != "keenetic-rci" || len(body.AccessPoints) > 256 {
				networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_MESH_TOPOLOGY"})
				return
			}
			for i := range body.AccessPoints {
				if body.AccessPoints[i].ID == "" {
					networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_ACCESS_POINT"})
					return
				}
				if body.AccessPoints[i].State == "" {
					body.AccessPoints[i].State = "observed"
				}
			}
			r.mu.Lock()
			d := r.devices[body.DeviceID]
			if d.ID == "" {
				d = networkDevice{ID: body.DeviceID, Kind: "mesh-controller"}
			}
			d.Adapter = body.Adapter
			d.MeshAPs = body.AccessPoints
			d.State = "topology_observed"
			d.Management = "read_only_capability_probe"
			d.Capabilities = appendUnique(d.Capabilities, "mesh.read", "mesh.topology.read")
			for _, op := range body.SupportedOperations {
				if op == "add" || op == "remove" || op == "restart" {
					d.Capabilities = appendUnique(d.Capabilities, "mesh."+op)
				}
			}
			d.LastSeen = time.Now().UTC()
			d.Source = appendUnique(d.Source, "keenetic-rci")
			r.devices[d.ID] = d
			err := r.saveLocked()
			r.mu.Unlock()
			if err != nil {
				networkDeviceJSON(w, 500, map[string]string{"error": "REGISTRY_SAVE_FAILED"})
				return
			}
			networkDeviceJSON(w, 200, d)
		case req.Method == http.MethodPost && path == "/mesh/action":
			var body struct {
				DeviceID      string `json:"device_id"`
				Operation     string `json:"operation"`
				AccessPointID string `json:"access_point_id"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(&body) != nil || body.DeviceID == "" || body.AccessPointID == "" || (body.Operation != "add" && body.Operation != "remove" && body.Operation != "restart") {
				networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_MESH_ACTION"})
				return
			}
			if d, ok := r.devices[body.DeviceID]; ok && d.Endpoint != "" && (d.Adapter == "keenetic-rci" || d.Adapter == "rci") {
				var command any
				if body.Operation == "add" {
					command = map[string]any{"mws": map[string]any{"acquire": map[string]any{"id": body.AccessPointID}}}
				} else if body.Operation == "remove" {
					command = map[string]any{"no": map[string]any{"mws": map[string]any{"member": map[string]any{"id": body.AccessPointID}}}}
				} else {
					networkDeviceJSON(w, http.StatusBadRequest, map[string]string{"error": "UNSUPPORTED_REMOTE_MESH_OPERATION"})
					return
				}
				code, result, err := remoteRequest(req.Context(), d, http.MethodPost, "/rci/", command)
				if err != nil || code < 200 || code >= 300 || rciResultAccepted(result) != nil {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "REMOTE_RCI_OPERATION_FAILED"})
					return
				}
				networkDeviceJSON(w, http.StatusOK, map[string]any{"state": "command_applied", "operation": body.Operation, "result": result})
				return
			}
			if d, ok := r.devices[body.DeviceID]; ok && d.Adapter == "routerforge-core" {
				command := map[string]any{"operation": body.Operation, "access_point_id": body.AccessPointID}
				code, result, err := remoteRequest(req.Context(), d, http.MethodPost, "/api/native-gateway/v1/mesh/action", command)
				if err != nil || code < 200 || code >= 300 || rciResultAccepted(result) != nil {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "REMOTE_NATIVE_GATEWAY_OPERATION_FAILED"})
					return
				}
				networkDeviceJSON(w, http.StatusOK, map[string]any{"state": "command_applied", "operation": body.Operation, "result": result})
				return
			}
			if d, ok := r.devices[body.DeviceID]; ok && d.Adapter == "keenetic-rci" {
				result, err := nativeMeshAction(req.Context(), body.Operation, body.AccessPointID)
				if err != nil || rciResultAccepted(result) != nil {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "MESH_RCI_OPERATION_FAILED"})
					return
				}
				networkDeviceJSON(w, http.StatusOK, map[string]any{"state": "command_applied", "operation": body.Operation, "result": result})
				return
			}
			networkDeviceJSON(w, http.StatusConflict, map[string]string{"error": "MESH_CONTROLLER_OPERATION_REQUIRES_SUPPORTED_RCI_AND_HARDWARE"})
		case req.Method == http.MethodGet && strings.HasSuffix(path, "/metrics"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/metrics")
			r.mu.Lock()
			d, ok := r.devices[id]
			r.mu.Unlock()
			if !ok {
				networkDeviceJSON(w, 404, map[string]string{"error": "DEVICE_NOT_FOUND"})
				return
			}
			if d.Endpoint == "" && d.Adapter == "keenetic-rci" {
				if aps, metrics, err := nativeMeshSnapshot(req.Context()); err == nil {
					d.MeshAPs = aps
					d.Metrics = metrics
					d.State = "topology_observed"
					d.LastSeen = time.Now().UTC()
					r.mu.Lock()
					r.devices[d.ID] = d
					_ = r.saveLocked()
					r.mu.Unlock()
				} else {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "NATIVE_RCI_UNAVAILABLE"})
					return
				}
			} else if d.Endpoint != "" && (d.Adapter == "keenetic-rci" || d.Adapter == "rci") {
				code, data, err := remoteRequest(req.Context(), d, http.MethodGet, "/rci/show/mws/member", nil)
				if err != nil || code < 200 || code >= 300 {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "REMOTE_RCI_UNAVAILABLE"})
					return
				}
				aps, metrics, err := parseMeshSnapshot(data)
				if err != nil {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "REMOTE_RCI_INVALID_TOPOLOGY"})
					return
				}
				d.MeshAPs, d.Metrics, d.State, d.LastSeen = aps, metrics, "topology_observed", time.Now().UTC()
				r.mu.Lock()
				r.devices[d.ID] = d
				_ = r.saveLocked()
				r.mu.Unlock()
			} else if d.Endpoint != "" && d.Adapter == "routerforge-core" {
				code, data, err := remoteRequest(req.Context(), d, http.MethodGet, "/api/native-gateway/v1/interfaces", nil)
				if err != nil || code < 200 || code >= 300 {
					networkDeviceJSON(w, http.StatusBadGateway, map[string]string{"error": "REMOTE_NATIVE_GATEWAY_UNAVAILABLE"})
					return
				}
				d.Metrics, d.State, d.LastSeen = data, "reachable", time.Now().UTC()
				r.mu.Lock()
				r.devices[d.ID] = d
				_ = r.saveLocked()
				r.mu.Unlock()
			}
			networkDeviceJSON(w, 200, map[string]any{"id": d.ID, "state": d.State, "management": d.Management, "auth_state": d.AuthState, "capabilities": d.Capabilities, "metrics": d.Metrics})
		case (req.Method == http.MethodPatch || req.Method == http.MethodDelete) && strings.HasPrefix(path, "/"):
			id, err := url.PathUnescape(strings.TrimPrefix(path, "/"))
			if err != nil || id == "" {
				networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_DEVICE_ID"})
				return
			}
			r.mu.Lock()
			d, ok := r.devices[id]
			if !ok {
				r.mu.Unlock()
				networkDeviceJSON(w, http.StatusNotFound, map[string]string{"error": "DEVICE_NOT_FOUND"})
				return
			}
			if req.Method == http.MethodDelete {
				delete(r.devices, id)
			} else {
				var body struct {
					Name string `json:"name"`
				}
				if json.NewDecoder(http.MaxBytesReader(w, req.Body, 2048)).Decode(&body) != nil || len(body.Name) > 64 {
					r.mu.Unlock()
					networkDeviceJSON(w, 400, map[string]string{"error": "INVALID_DEVICE_NAME"})
					return
				}
				d.Name = strings.TrimSpace(body.Name)
				r.devices[id] = d
			}
			err = r.saveLocked()
			r.mu.Unlock()
			if err != nil {
				networkDeviceJSON(w, 500, map[string]string{"error": "REGISTRY_SAVE_FAILED"})
				return
			}
			if req.Method == http.MethodDelete {
				networkDeviceJSON(w, http.StatusNoContent, nil)
			} else {
				networkDeviceJSON(w, http.StatusOK, d)
			}
		default:
			networkDeviceJSON(w, http.StatusNotFound, map[string]string{"error": "DEVICE_ROUTE_NOT_FOUND"})
		}
	}
	return h
}

func networkDeviceValidation(d networkDevice) error {
	if d.ID == "" || d.Kind == "" || d.State == "" || d.Management == "" {
		return fmt.Errorf("invalid device")
	}
	return nil
}

func validNetworkEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "vpn+https"
}

func networkEndpointURL(endpoint, path string) (*url.URL, error) {
	if !validNetworkEndpoint(endpoint) {
		return nil, errors.New("invalid endpoint")
	}
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return nil, err
	}
	// vpn+https is a persisted label for an HTTPS endpoint reached through the
	// host's existing VPN route. The OS routing table, not a second transport,
	// selects the tunnel.
	if u.Scheme == "vpn+https" {
		u.Scheme = "https"
	}
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	return u, nil
}

func probeRemoteEndpoint(ctx context.Context, d networkDevice) (string, map[string]any, error) {
	path := "/api/v1/capabilities"
	if d.Adapter == "keenetic-rci" || d.Adapter == "rci" {
		path = "/rci/show/version"
	} else if d.Adapter == "routerforge-core" {
		path = "/api/native-gateway/v1/interfaces"
	}
	u, err := networkEndpointURL(d.Endpoint, path)
	if err != nil {
		return "invalid_endpoint", nil, errors.New("invalid endpoint")
	}
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "unavailable", nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return "unavailable", nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 {
		return "invalid_response", nil, errors.New("response unavailable")
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return "authorization_required", nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return "unavailable", nil, fmt.Errorf("remote HTTP %d", res.StatusCode)
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return "invalid_response", nil, errors.New("invalid JSON")
	}
	return "reachable", data, nil
}

func remoteRequest(ctx context.Context, d networkDevice, method, path string, payload any) (int, map[string]any, error) {
	u, err := networkEndpointURL(d.Endpoint, strings.TrimRight(func() string {
		x, _ := url.Parse(d.Endpoint)
		if x == nil {
			return ""
		}
		return x.Path
	}(), "/")+path)
	if err != nil {
		return 0, nil, err
	}
	cred, err := (keeneticrci.DefaultStore()).LoadNamed(d.CredentialRef)
	if err != nil || cred.Token == "" {
		return http.StatusUnauthorized, nil, keeneticrci.ErrCredential
	}
	var body io.Reader
	if payload != nil {
		raw, e := json.Marshal(payload)
		if e != nil {
			return 0, nil, e
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cred.Token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return res.StatusCode, nil, errors.New("response unavailable")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, nil, fmt.Errorf("remote HTTP %d", res.StatusCode)
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return res.StatusCode, nil, errors.New("invalid JSON")
	}
	return res.StatusCode, data, nil
}

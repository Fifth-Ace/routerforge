package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const networkDevicesPath = "/opt/etc/routerforge/network-devices.json"
const networkDevicesLimit = 256 << 10

type networkDevice struct {
	ID           string    `json:"id"`
	Name         string    `json:"name,omitempty"`
	Kind         string    `json:"kind"`
	MAC          string    `json:"mac,omitempty"`
	IPv4         []string  `json:"ipv4,omitempty"`
	IPv6         []string  `json:"ipv6,omitempty"`
	Segment      string    `json:"segment,omitempty"`
	State        string    `json:"state"`
	Source       []string  `json:"source,omitempty"`
	LastSeen     time.Time `json:"last_seen"`
	Management   string    `json:"management"`
	Capabilities []string  `json:"capabilities,omitempty"`
	MeshParent   string    `json:"mesh_parent,omitempty"`
	Backhaul     string    `json:"backhaul,omitempty"`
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

func appendUnique(items []string, value string) []string {
	for _, x := range items {
		if x == value {
			return items
		}
	}
	return append(items, value)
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

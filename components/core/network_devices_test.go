package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestNetworkDeviceRegistryPersistsAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network-devices.json")
	r := newNetworkDeviceRegistry(path)
	r.mu.Lock()
	r.devices["mac:aa:bb:cc:dd:ee:ff"] = networkDevice{ID: "mac:aa:bb:cc:dd:ee:ff", Kind: "mesh-ap", State: "added", Management: "not_authorized"}
	if err := r.saveLocked(); err != nil {
		r.mu.Unlock()
		t.Fatal(err)
	}
	r.mu.Unlock()
	reloaded := newNetworkDeviceRegistry(path)
	if _, ok := reloaded.devices["mac:aa:bb:cc:dd:ee:ff"]; !ok {
		t.Fatal("device was not persisted")
	}
}

func TestNetworkDeviceHandlerRequiresAuthAndListsDevices(t *testing.T) {
	r := newNetworkDeviceRegistry(filepath.Join(t.TempDir(), "network-devices.json"))
	r.devices["ip:192.0.2.1"] = networkDevice{ID: "ip:192.0.2.1", Kind: "unknown", State: "found", Management: "not_authorized"}
	h := networkDeviceHandler(r, func(req *http.Request) bool { return req.Header.Get("X-Test-Auth") == "ok" })
	unauth := httptest.NewRecorder()
	h(unauth, httptest.NewRequest(http.MethodGet, "/api/network/devices", nil))
	if unauth.Code != http.StatusForbidden {
		t.Fatalf("unauth=%d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/network/devices", nil)
	req.Header.Set("X-Test-Auth", "ok")
	out := httptest.NewRecorder()
	h(out, req)
	if out.Code != http.StatusOK {
		t.Fatalf("status=%d", out.Code)
	}
	var body struct {
		Devices []networkDevice `json:"devices"`
	}
	if json.Unmarshal(out.Body.Bytes(), &body) != nil || len(body.Devices) != 1 {
		t.Fatalf("body=%s", out.Body.String())
	}
}

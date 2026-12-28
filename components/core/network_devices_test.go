package main

import (
	"bytes"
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

func TestNetworkEndpointAndMeshImport(t *testing.T) {
	if validNetworkEndpoint("http://router.example") || validNetworkEndpoint("https://user:x@router.example") || validNetworkEndpoint("https://router.example/?x=1") {
		t.Fatal("unsafe endpoint accepted")
	}
	if !validNetworkEndpoint("https://router.example") && !validNetworkEndpoint("vpn+https://10.0.0.1") {
		t.Fatal("supported endpoint rejected")
	}
	r := newNetworkDeviceRegistry(filepath.Join(t.TempDir(), "devices.json"))
	h := networkDeviceHandler(r, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/network/devices/mesh/import", bytes.NewBufferString(`{"device_id":"router-1","adapter":"keenetic-rci","access_points":[{"id":"ap-1","name":"Hall","state":"online"}]}`))
	out := httptest.NewRecorder()
	h(out, req)
	if out.Code != http.StatusOK {
		t.Fatalf("mesh import status=%d body=%s", out.Code, out.Body.String())
	}
	if len(r.devices["router-1"].MeshAPs) != 1 {
		t.Fatal("mesh topology not stored")
	}
	act := httptest.NewRecorder()
	h(act, httptest.NewRequest(http.MethodPost, "/api/network/devices/mesh/action", bytes.NewBufferString(`{"device_id":"router-1","operation":"restart","access_point_id":"ap-1"}`)))
	if act.Code != http.StatusBadGateway {
		t.Fatalf("mesh action status=%d", act.Code)
	}
}

func TestRemoteTransportRejectsDeviceSideRCIFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		body any
		fail bool
	}{
		{"ok", map[string]any{"status": "ok"}, false},
		{"nested-ok", map[string]any{"result": map[string]any{"status": "accepted"}}, false},
		{"status-error", map[string]any{"status": "error"}, true},
		{"error-field", map[string]any{"error": "invalid command"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rciResultAccepted(tc.body); (got != nil) != tc.fail {
				t.Fatalf("failure=%v, got=%v", tc.fail, got)
			}
		})
	}
}

func TestVPNEndpointUsesHTTPSTransport(t *testing.T) {
	u, err := networkEndpointURL("vpn+https://10.0.0.1:8443/base", "/base/rci/show/version")
	if err != nil || u.Scheme != "https" || u.Host != "10.0.0.1:8443" || u.Path != "/base/rci/show/version" {
		t.Fatalf("normalized VPN endpoint=%v err=%v", u, err)
	}
}

func TestRemoteDeviceRequiresCredentialReference(t *testing.T) {
	r := newNetworkDeviceRegistry(filepath.Join(t.TempDir(), "devices.json"))
	h := networkDeviceHandler(r, nil)
	bad := httptest.NewRecorder()
	h(bad, httptest.NewRequest(http.MethodPost, "/api/network/devices/remote", bytes.NewBufferString(`{"id":"r1","endpoint":"https://router.example","adapter":"rfs"}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("missing credential ref accepted: %d", bad.Code)
	}
	ok := httptest.NewRecorder()
	h(ok, httptest.NewRequest(http.MethodPost, "/api/network/devices/remote", bytes.NewBufferString(`{"id":"r1","endpoint":"https://10.0.0.1","adapter":"rfs","credential_ref":"cred:r1"}`)))
	if ok.Code != http.StatusCreated || r.devices["r1"].CredentialRef != "cred:r1" {
		t.Fatalf("remote add failed: %d", ok.Code)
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

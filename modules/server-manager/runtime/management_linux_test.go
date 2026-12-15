package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeManagementCredentialAndGuard(t *testing.T) {
	state := monitorState(t, true)
	m := newMonitor()
	m.credentials.dir = filepath.Join(t.TempDir(), "credentials")
	b, ok := managementBinding(state, fixtureConnection)
	if !ok {
		t.Fatal("management binding unavailable")
	}
	if e := m.credentials.save(b, testToken); e != nil {
		t.Fatal(e)
	}
	h := handler(fixed{state: state}, m)
	token := strings.Repeat("m", 43)
	call := func(path string, data any, auth bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(data)
		r := httptest.NewRequest("POST", path, bytes.NewReader(raw))
		if auth {
			r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), testToken) {
			t.Fatal("token leaked")
		}
		return w
	}
	rpc := map[string]any{"connectionId": fixtureConnection, "etag": state.Current.ETag, "request": map[string]string{"action": "profiles"}}
	if w := call("/v1/management-backup", rpc, true); w.Code != 200 || !strings.Contains(w.Body.String(), "RFS_MANAGEMENT_TOKEN_REQUIRED") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("/v1/management-backup", rpc, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	spec := map[string]string{"connectionId": fixtureConnection, "etag": "stale", "confirm": fixtureConnection, "action": "save", "token": token}
	if w := call("/v1/management-credential", spec, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	spec["etag"] = state.Current.ETag
	if w := call("/v1/management-credential", spec, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("/v1/management-credential", spec, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if got, e := m.managementStore().load(b); e != nil || got != token {
		t.Fatal("management token missing")
	}
	if got, e := m.credentials.load(b); e != nil || got != testToken {
		t.Fatal("monitor token changed")
	}
	w := request(h, "GET", "/v1/devices")
	if !strings.Contains(w.Body.String(), `"managementConfigured":true`) || strings.Contains(w.Body.String(), token) {
		t.Fatal("bad management projection")
	}
	for _, path := range []string{"/v1/management-download", "/v1/management-import"} {
		if w := call(path, rpc, false); w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
	spec["action"] = "remove"
	spec["token"] = ""
	if w := call("/v1/management-credential", spec, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if m.managementConfigured(state, fixtureConnection) {
		t.Fatal("management token still configured")
	}
	if got, e := m.credentials.load(b); e != nil || got != testToken {
		t.Fatal("monitor token removed")
	}
}

func TestUnifiedTokenScopeAndLegacy(t *testing.T) {
	state := monitorState(t, true)
	m := newMonitor()
	m.credentials.dir = filepath.Join(t.TempDir(), "credentials")
	b, ok := connectionBinding(state, fixtureConnection)
	if !ok {
		t.Fatal("binding")
	}
	for _, tt := range []struct{ body, want string }{
		{`{"schemaVersion":1,"readOnly":true,"capabilities":[],"tokenScope":"universal"}`, "universal"},
		{`{"schemaVersion":1,"readOnly":true,"capabilities":[],"tokenScope":"monitor"}`, "monitor"},
		{`{"schemaVersion":1,"readOnly":true,"capabilities":[]}`, "monitor"},
		{`{"schemaVersion":1,"readOnly":true,"capabilities":[],"tokenScope":"root"}`, ""},
		{`{"schemaVersion":1,"readOnly":false,"capabilities":[],"tokenScope":"universal"}`, ""},
	} {
		scope, e := decodeTokenScope(strings.NewReader(tt.body))
		if scope != tt.want || (e == nil) != (tt.want != "") {
			t.Fatal(scope, e)
		}
	}
	if e := m.bindUnified(b, testToken, "monitor"); e != nil {
		t.Fatal(e)
	}
	if m.managementConfigured(state, fixtureConnection) {
		t.Fatal("read only promoted")
	}
	legacy := strings.Repeat("m", 43)
	if e := m.managementStore().save(b, legacy); e != nil {
		t.Fatal(e)
	}
	if e := m.bindUnified(b, testToken, "monitor"); e != nil {
		t.Fatal(e)
	}
	if got, e := m.managementStore().load(b); e != nil || got != legacy {
		t.Fatal("legacy lost")
	}
	if e := m.bindUnified(b, testToken, "universal"); e != nil {
		t.Fatal(e)
	}
	if !m.unifiedConfigured(b) {
		t.Fatal("universal not bound")
	}
	if e := m.bindUnified(b, legacy, "monitor"); e != nil {
		t.Fatal(e)
	}
	if m.managementConfigured(state, fixtureConnection) {
		t.Fatal("old universal left bound")
	}
}

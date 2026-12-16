package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sharedFixture() sharedProfile {
	source := "12345678-1234-1234-1234-123456789012"
	return sharedProfile{ID: sharedID(source, "DSNAS"), Source: source, SourceName: "Source VPS", Profile: "DSNAS", Label: "NAS", Path: "/Backups/DS1", Credentials: sharedSFTP{Host: "nas.example", Port: 22022, Username: "fixture-user", Auth: "password", Fingerprint: "SHA256:" + strings.Repeat("A", 43), Secret: "fixture-password"}}
}
func TestSharedStorageEncryptedVault(t *testing.T) {
	p := sharedFixture()
	v := credentialStore{dir: filepath.Join(t.TempDir(), "common")}
	if e := saveShared(v, p); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(v.dir, p.ID+".json"))
	if e != nil || bytes.Contains(raw, []byte(p.Credentials.Secret)) {
		t.Fatal("plaintext or missing record")
	}
	rows, e := listShared(v)
	if e != nil || len(rows) != 1 || rows[0].Path != p.Path {
		t.Fatal("bad list", e)
	}
	wire, _ := json.Marshal(rows)
	if bytes.Contains(wire, []byte(p.Credentials.Secret)) || bytes.Contains(wire, []byte(`"secret"`)) {
		t.Fatal("secret projected")
	}
	q, e := loadShared(v, p.ID)
	if e != nil || q != p {
		t.Fatal("load failed", e)
	}
	if e = os.Remove(filepath.Join(v.dir, vaultKeyName)); e != nil {
		t.Fatal(e)
	}
	if saveShared(v, p) == nil {
		t.Fatal("lost key recreated")
	}
}
func TestSharedStorageProjectionValidation(t *testing.T) {
	p := sharedFixture()
	c := p.Credentials
	c.Secret = ""
	r := remoteStorageProfile{ID: p.Profile, Backend: "sftp", Format: "rff", Repository: "sftp:alias:" + p.Path, SFTP: c}
	q, ok := remoteShared(r, p.Source, p.SourceName)
	if !ok || q.ID != p.ID || q.Path != p.Path || q.Credentials.Secret != "" {
		t.Fatal("bad profile projection")
	}
	r.Repository = "sftp:alias:/Backups/../private"
	if _, ok := remoteShared(r, p.Source, p.SourceName); ok {
		t.Fatal("traversal accepted")
	}
	r.Repository = "sftp:alias:" + p.Path
	r.SFTP.Secret = "unexpected"
	if _, ok := remoteShared(r, p.Source, p.SourceName); ok {
		t.Fatal("secret in public profile accepted")
	}
}
func TestSharedStorageHTTPNoRawExport(t *testing.T) {
	s := monitorState(t, true)
	m := newMonitor()
	m.credentials.dir = filepath.Join(t.TempDir(), "credentials")
	b, ok := managementBinding(s, fixtureConnection)
	if !ok {
		t.Fatal("binding")
	}
	if e := m.managementStore().save(b, strings.Repeat("m", 43)); e != nil {
		t.Fatal(e)
	}
	p := sharedFixture()
	if e := saveShared(m.sharedStore(), p); e != nil {
		t.Fatal(e)
	}
	h := handler(fixed{state: s}, m)
	call := func(action map[string]string, auth bool) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"connectionId": fixtureConnection, "etag": s.Current.ETag, "request": action})
		r := httptest.NewRequest("POST", "/v1/management-backup", bytes.NewReader(raw))
		if auth {
			r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), p.Credentials.Secret) {
			t.Fatal("secret in HTTP response")
		}
		return w
	}
	if w := call(map[string]string{"action": "shared-storage-list"}, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call(map[string]string{"action": "shared-storage-list"}, true); w.Code != 200 || !strings.Contains(w.Body.String(), p.ID) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(map[string]string{"action": "shared-storage-export", "profile": "DSNAS"}, true); w.Code != 200 || !strings.Contains(w.Body.String(), "SHARED_STORAGE_REQUEST_INVALID") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestSharedStorageReuseAfterSourceUnavailable(t *testing.T) {
	s := monitorState(t, true)
	m := newMonitor()
	m.credentials.dir = filepath.Join(t.TempDir(), "credentials")
	b, ok := managementBinding(s, fixtureConnection)
	if !ok {
		t.Fatal("binding")
	}
	if e := m.managementStore().save(b, strings.Repeat("m", 43)); e != nil {
		t.Fatal(e)
	}
	p := sharedFixture()
	c := p.Credentials
	c.Secret = ""
	r := remoteStorageProfile{ID: p.Profile, Backend: "sftp", Format: "rff", Repository: "sftp:alias:" + p.Path, SFTP: c}
	calls := 0
	call := func(_ context.Context, bind binding, token string, v any) managementResult {
		calls++
		raw, _ := json.Marshal(v)
		var a map[string]json.RawMessage
		_ = json.Unmarshal(raw, &a)
		var action string
		_ = json.Unmarshal(a["action"], &action)
		switch action {
		case "shared-storage-export":
			if calls != 1 || bind != b {
				t.Fatal("wrong source")
			}
			return sharedResult(map[string]any{"profile": r, "secret": p.Credentials.Secret})
		case "profile-add":
			if calls != 2 {
				t.Fatal("unexpected source retry")
			}
			var spec struct {
				ID          string     `json:"id"`
				Repository  string     `json:"repository"`
				Initialize  bool       `json:"initialize"`
				Credentials sharedSFTP `json:"credentials"`
			}
			if json.Unmarshal(a["spec"], &spec) != nil || spec.ID != "RestoredNAS" || spec.Repository != p.Path || spec.Initialize || spec.Credentials != p.Credentials {
				t.Fatal("incorrect destination request")
			}
			r.ID = spec.ID
			return sharedResult(r)
		default:
			t.Fatal("unexpected operation", action)
			return managementResult{}
		}
	}
	req := httptest.NewRequest("POST", "/v1/management-backup", nil)
	raw, _ := json.Marshal(map[string]string{"action": "shared-storage-import", "source": fixtureConnection, "profile": "DSNAS"})
	res := m.sharedActionWith(s, b, strings.Repeat("m", 43), raw, "shared-storage-import", req, call)
	if !res.OK || bytes.Contains(res.Result, []byte(p.Credentials.Secret)) {
		t.Fatal("bad import", res.Error)
	}
	if e := m.managementStore().remove(fixtureConnection); e != nil {
		t.Fatal(e)
	} // source token is no longer available
	raw, _ = json.Marshal(map[string]any{"action": "shared-storage-connect", "id": sharedID(fixtureConnection, "DSNAS"), "profile": "RestoredNAS", "path": p.Path, "initialize": false})
	res = m.sharedActionWith(s, b, strings.Repeat("t", 43), raw, "shared-storage-connect", req, call)
	if !res.OK || bytes.Contains(res.Result, []byte(p.Credentials.Secret)) || calls != 2 {
		t.Fatal("reuse failed", res.Error)
	}
}

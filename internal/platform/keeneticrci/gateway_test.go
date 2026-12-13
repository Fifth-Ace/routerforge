package keeneticrci

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGatewayLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "registry")
	g := &GatewayRegistry{Dir: dir}
	apply := func(a GatewayAction) GatewayResult {
		t.Helper()
		r, e := g.Apply(a)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	m := GatewayManifest{ID: "org.example.reader", Name: "Reader", Version: 1, Capabilities: []string{"interfaces.read", "policies.read"}}
	r := apply(GatewayAction{Action: "register", Manifest: &m})
	if r.Token != "" || r.Integrations[0].Active {
		t.Fatal("implicit access")
	}
	if _, e := g.Apply(GatewayAction{Action: "grant", ID: m.ID, Grants: []string{"dns.resolvers.read"}}); e == nil {
		t.Fatal("grant beyond manifest")
	}
	token := apply(GatewayAction{Action: "grant", ID: m.ID, Grants: []string{"interfaces.read"}}).Token
	assert := func(r *GatewayRegistry, token, cap, id string, allowed bool) {
		t.Helper()
		got, ok, e := r.Authorize(token, cap)
		if e != nil || got != id || ok != allowed {
			t.Fatalf("authorization: %q %v %v", got, ok, e)
		}
	}
	assert(g, token, "interfaces.read", m.ID, true)
	assert(g, token, "policies.read", m.ID, false)
	g = &GatewayRegistry{Dir: dir}
	assert(g, token, "interfaces.read", m.ID, true)
	raw, e := os.ReadFile(filepath.Join(dir, "registry.json"))
	if e != nil || strings.Contains(string(raw), token) {
		t.Fatal("plaintext persisted", e)
	}
	out, e := g.List()
	b, _ := json.Marshal(out)
	if e != nil || strings.Contains(string(b), "digest") || strings.Contains(string(b), token) {
		t.Fatal("secret returned")
	}
	next := apply(GatewayAction{Action: "rotate", ID: m.ID}).Token
	if next == token {
		t.Fatal("token reused")
	}
	assert(g, token, "interfaces.read", "", false)
	assert(g, next, "interfaces.read", m.ID, true)
	m2 := m
	m2.ID = "org.example.other"
	apply(GatewayAction{Action: "register", Manifest: &m2})
	other := apply(GatewayAction{Action: "grant", ID: m2.ID, Grants: []string{"policies.read"}}).Token
	assert(g, other, "policies.read", m2.ID, true)
	apply(GatewayAction{Action: "revoke", ID: m.ID})
	assert(g, next, "interfaces.read", "", false)
	assert(g, other, "policies.read", m2.ID, true)
	apply(GatewayAction{Action: "remove", ID: m.ID})
	if e := os.WriteFile(filepath.Join(dir, "registry.json"), []byte("null"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e := g.Authorize(other, "policies.read"); e == nil {
		t.Fatal("invalid registry accepted")
	}
}

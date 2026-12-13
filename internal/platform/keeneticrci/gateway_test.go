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

func TestGatewayRegisterAndGrant(t *testing.T) {
	g := &GatewayRegistry{Dir: filepath.Join(t.TempDir(), "registry")}
	m := GatewayManifest{ID: "org.example.full", Name: "Full reader", Version: 1, Capabilities: append([]string(nil), GatewayCapabilities...)}
	if _, err := g.Apply(GatewayAction{Action: "register_and_grant", Manifest: &m, Grants: []string{"native.write"}}); err == nil {
		t.Fatal("unknown grant accepted")
	}
	if _, err := g.Apply(GatewayAction{Action: "register_and_grant", Manifest: &m}); err == nil {
		t.Fatal("implicit grant accepted")
	}
	if rows, err := g.List(); err != nil || len(rows.Integrations) != 0 {
		t.Fatal("invalid request persisted", err)
	}
	out, err := g.Apply(GatewayAction{Action: "register_and_grant", Manifest: &m, Grants: m.Capabilities})
	if err != nil || len(out.Token) != 64 || len(out.Integrations) != 1 || !out.Integrations[0].Active {
		t.Fatal("registration and grant failed", err)
	}
	for _, cap := range GatewayCapabilities {
		if id, allowed, err := g.Authorize(out.Token, cap); err != nil || id != m.ID || !allowed {
			t.Fatal(cap, id, allowed, err)
		}
	}
	if _, allowed, err := g.Authorize(out.Token, "native.write"); err != nil || allowed {
		t.Fatal("write grant", err)
	}
	if _, err := g.Apply(GatewayAction{Action: "register_and_grant", Manifest: &m, Grants: m.Capabilities}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := g.Apply(GatewayAction{Action: "revoke", ID: m.ID}); err != nil {
		t.Fatal(err)
	}
	if id, allowed, err := g.Authorize(out.Token, "interfaces.read"); err != nil || id != "" || allowed {
		t.Fatal("revoked token accepted", err)
	}
}

func TestGatewayRegisterAndGrantSelective(t *testing.T) {
	g := &GatewayRegistry{Dir: filepath.Join(t.TempDir(), "registry")}
	m := GatewayManifest{ID: "org.example.selective", Name: "Selective reader", Version: 1, Capabilities: append([]string(nil), GatewayCapabilities...)}
	out, err := g.Apply(GatewayAction{Action: "register_and_grant", Manifest: &m, Grants: []string{"interfaces.read"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, cap := range GatewayCapabilities {
		if id, allowed, err := g.Authorize(out.Token, cap); err != nil || id != m.ID || allowed != (cap == "interfaces.read") {
			t.Fatal(cap, id, allowed, err)
		}
	}
}

func TestGatewayOpenAccess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "registry")
	g := &GatewayRegistry{Dir: dir}
	apply := func(a GatewayAction) GatewayResult {
		t.Helper()
		out, e := g.Apply(a)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	check := func(token, cap string, want bool) {
		t.Helper()
		_, ok, e := g.Authorize(token, cap)
		if e != nil || ok != want {
			t.Fatalf("%s: %v %v", cap, ok, e)
		}
	}
	check("", "interfaces.read", false)
	m := GatewayManifest{ID: "reader", Name: "Reader", Version: 1, Capabilities: GatewayCapabilities}
	token := apply(GatewayAction{Action: "register_and_grant", Manifest: &m, Grants: []string{"interfaces.read"}}).Token
	if out := apply(GatewayAction{Action: "enable_open_access"}); !out.OpenAccess || len(out.Integrations) != 1 || out.Token != "" {
		t.Fatal(out)
	}
	g = &GatewayRegistry{Dir: dir}
	if out, e := g.List(); e != nil || !out.OpenAccess {
		t.Fatal(out, e)
	}
	for _, cap := range GatewayCapabilities {
		check("", cap, true)
		check("unregistered", cap, true)
		check(token, cap, true)
	}
	check("", "native.write", false)
	if out := apply(GatewayAction{Action: "disable_open_access"}); out.OpenAccess {
		t.Fatal(out)
	}
	check("", "interfaces.read", false)
	check(token, "interfaces.read", true)
	check(token, "policies.read", false)
	g = &GatewayRegistry{Dir: dir}
	check("", "interfaces.read", false)
	apply(GatewayAction{Action: "enable_open_access"})
	apply(GatewayAction{Action: "revoke", ID: m.ID})
	check(token, "interfaces.read", true)
	apply(GatewayAction{Action: "disable_open_access"})
	check(token, "interfaces.read", false)
	fresh := &GatewayRegistry{Dir: filepath.Join(t.TempDir(), "restored")}
	if out, e := fresh.List(); e != nil || out.OpenAccess {
		t.Fatal(out, e)
	}
}

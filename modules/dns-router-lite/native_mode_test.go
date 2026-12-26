package lite

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
)

type nativeFixture struct {
	rows   []map[string]any
	writes []string
	reject string
}

func (f *nativeFixture) Command(_ context.Context, command string) (string, error) {
	if command == "show ip name-server" {
		doc, err := json.Marshal(map[string]any{"server": f.rows})
		return string(doc), err
	}
	f.writes = append(f.writes, command)
	fields := strings.Fields(strings.TrimPrefix(command, "no "))
	if len(fields) != 4 || fields[0] != "ip" || fields[1] != "name-server" || fields[2] != "192.168.10.1:55358" {
		return "", fmt.Errorf("unexpected mutation: %s", command)
	}
	if strings.HasPrefix(command, "no ") {
		f.rows = slices.DeleteFunc(f.rows, func(row map[string]any) bool { return row["domain"] == fields[3] && row["address"] == "192.168.10.1" })
	} else {
		if fields[3] == f.reject {
			return "", fmt.Errorf("Keenetic registration refused for %s", f.reject)
		}
		f.rows = append(f.rows, map[string]any{"address": "192.168.10.1", "port": 55358, "domain": fields[3], "service": "manual", "interface": ""})
	}
	return "OK", nil
}

func TestKeeneticScopedCapacity(t *testing.T) {
	for _, count := range []int{63, 64, 175, 1000, 10000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			cfg := fixtureConfig(t)
			cfg.Service.Listen = "192.168.10.1:55358"
			cfg.Service.AllowedNetworks = []string{"192.168.10.0/24", "127.0.0.0/8"}
			cfg.Rules = make([]dr.Rule, count)
			for i := range cfg.Rules {
				cfg.Rules[i] = dr.Rule{ID: fmt.Sprintf("cap-%d", i), Domain: fmt.Sprintf("d-%05d.cap.example", i), Match: "suffix", Upstream: cfg.Upstreams[0].ID}
			}
			zones, err := nativeZonesForConfig(cfg)
			if err != nil || len(zones) != count {
				t.Fatalf("plan: %d / %d: %v", len(zones), count, err)
			}
			f := &nativeFixture{rows: []map[string]any{{"address": "9.9.9.9", "port": 53, "domain": "", "service": "ISP"}}}
			m := &Manager{Path: filepath.Join(t.TempDir(), "dns.json"), nativeExecutor: f}
			if err = m.syncNative(context.Background(), zones); err != nil {
				t.Fatal(err)
			}
			state, err := m.loadNativeMode()
			if err != nil || len(f.rows) != count+1 || len(state.Owned) != count || len(state.PendingBatch) != 0 {
				t.Fatalf("registered=%d owned=%d pending=%d err=%v", len(f.rows)-1, len(state.Owned), len(state.PendingBatch), err)
			}
			m = &Manager{Path: m.Path, nativeExecutor: f, native: state}
			if err = m.syncNative(context.Background(), zones); err != nil || len(f.writes) != count {
				t.Fatalf("restart rewrote registration: writes=%d %v", len(f.writes), err)
			}
			if err = m.syncNative(context.Background(), nil); err != nil || len(f.rows) != 1 || f.rows[0]["service"] != "ISP" {
				t.Fatalf("rollback: rows=%d %v", len(f.rows), err)
			}
		})
	}
}

func TestKeeneticScopedRollbackOnFirmwareRejection(t *testing.T) {
	ctx := context.Background()
	f := &nativeFixture{rows: []map[string]any{{"address": "8.8.8.8", "port": 53, "domain": "user.example", "interface": "VPN"}}}
	m := &Manager{Path: filepath.Join(t.TempDir(), "dns.json"), nativeExecutor: f}
	prior := nativeZone{Listen: "192.168.10.1:55358", Domain: "prior.example"}
	if err := m.syncNative(ctx, []nativeZone{prior}); err != nil {
		t.Fatal(err)
	}
	wanted := make([]nativeZone, 175)
	for i := range wanted {
		wanted[i] = nativeZone{Listen: prior.Listen, Domain: fmt.Sprintf("d-%03d.cap.example", i)}
	}
	f.reject = wanted[158].Domain
	if err := m.syncNative(ctx, wanted); err == nil || !strings.Contains(err.Error(), f.reject) {
		t.Fatalf("missing firmware refusal: %v", err)
	}
	if len(f.rows) != 2 || f.rows[0]["interface"] != "VPN" || f.rows[1]["domain"] != prior.Domain || len(m.native.Owned) != 1 || len(m.native.PendingBatch) != 0 {
		t.Fatalf("failed registration left partial or damaged state: %v %+v", f.rows, m.native)
	}
}

func TestKeeneticScopedCombinesOnlyExistingAncestor(t *testing.T) {
	cfg := fixtureConfig(t)
	cfg.Service.Listen = "192.168.10.1:55358"
	cfg.Service.AllowedNetworks = []string{"192.168.10.0/24", "127.0.0.0/8"}
	cfg.Rules = nil
	for i, domain := range []string{"parent.example", "child.parent.example", "x.siblings.example", "y.siblings.example", "notparent.example"} {
		cfg.Rules = append(cfg.Rules, dr.Rule{ID: fmt.Sprint(i), Domain: domain, Match: "suffix", Upstream: cfg.Upstreams[0].ID})
	}
	zones, err := nativeZonesForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var actual []string
	for _, zone := range zones {
		actual = append(actual, zone.Domain)
	}
	slices.Sort(actual)
	expected := []string{"notparent.example", "parent.example", "x.siblings.example", "y.siblings.example"}
	if !slices.Equal(actual, expected) {
		t.Fatalf("scope changed: %v", actual)
	}
}

func TestKeeneticScopedSyncRestartAndRollback(t *testing.T) {
	ctx := context.Background()
	global := map[string]any{"address": "9.9.9.9", "port": 53, "domain": "", "service": "ISP"}
	custom := map[string]any{"address": "8.8.8.8", "port": 53, "domain": "user.example", "interface": "VPN"}
	fixture := &nativeFixture{rows: []map[string]any{global, custom}}
	manager := &Manager{Path: filepath.Join(t.TempDir(), "dns.json"), nativeExecutor: fixture}
	if err := manager.saveNativeMode(nativeMode{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	first := nativeZone{Listen: "192.168.10.1:55358", Domain: "2ip.io"}
	second := nativeZone{Listen: first.Listen, Domain: "next.example"}
	if err := manager.syncNative(ctx, []nativeZone{first}); err != nil {
		t.Fatal(err)
	}
	state, err := manager.loadNativeMode()
	if err != nil || !state.Enabled || len(state.Owned) != 1 {
		t.Fatalf("invalid ownership after registration: %+v %v", state, err)
	}
	manager = &Manager{Path: manager.Path, nativeExecutor: fixture, native: state}
	if err := manager.syncNative(ctx, []nativeZone{first}); err != nil || len(fixture.writes) != 1 {
		t.Fatalf("restart rewrote an existing registration: %v %v", fixture.writes, err)
	}
	// Reboot with volatile native DNS entries gone. Restore only from saved intent.
	fixture.rows = fixture.rows[:2]
	if err := manager.syncNative(ctx, []nativeZone{first}); err != nil || len(fixture.writes) != 2 {
		t.Fatalf("restart did not restore registration: %v %v", fixture.writes, err)
	}
	if err := manager.syncNative(ctx, []nativeZone{second}); err != nil {
		t.Fatal(err)
	}
	if err := manager.setNativeMode(false, dr.Config{}); err != nil {
		t.Fatal(err)
	}
	if len(fixture.rows) != 2 || fixture.rows[0]["address"] != global["address"] || fixture.rows[1]["interface"] != "VPN" {
		t.Fatalf("global or user configuration changed: %v", fixture.rows)
	}
}

func TestKeeneticScopedSyncRefusesForeignAndChangedRecords(t *testing.T) {
	ctx := context.Background()
	zone := nativeZone{Listen: "192.168.10.1:55358", Domain: "2ip.io"}
	f := &nativeFixture{rows: []map[string]any{{"address": "192.168.10.1", "port": 55358, "domain": "2ip.io", "interface": "VPN"}}}
	m := &Manager{Path: filepath.Join(t.TempDir(), "dns.json"), nativeExecutor: f}
	if err := m.syncNative(ctx, []nativeZone{zone}); err == nil || len(f.writes) != 0 {
		t.Fatal("adopted a matching user entry")
	}
	f.rows = []map[string]any{}
	if err := m.syncNative(ctx, []nativeZone{zone}); err != nil {
		t.Fatal(err)
	}
	f.rows[0]["interface"] = "VPN"
	if err := m.syncNative(ctx, nil); err == nil || len(f.writes) != 1 {
		t.Fatal("removed an entry with changed metadata")
	}
}

func TestKeeneticScopedProxyDoesNotAttributeClient(t *testing.T) {
	engine := &Engine{cfg: dr.Config{Service: &dr.ServiceConfig{Listen: "192.168.10.1:55358"}}}
	engine.nativeIngress.Store(true)
	engine.addTrace(Trace{Client: "192.168.10.1", Name: "2ip.io", DeviceMAC: "02:11:22:33:44:55", DeviceName: "router", DeviceGroup: "home"})
	engine.addTrace(Trace{Client: "192.168.10.10", Name: "2ip.io", DeviceName: "client"})
	rows := engine.Traces("")
	if rows[0].Ingress != "keenetic-dns-proxy" || rows[0].DeviceMAC != "" || rows[0].DeviceName != "" || rows[0].DeviceGroup != "" || rows[1].DeviceName != "client" {
		t.Fatalf("unexpected client attribution: %+v", rows)
	}
}

func TestKeeneticScopedPlanRejectsGlobalAndLoops(t *testing.T) {
	cfg := fixtureConfig(t)
	cfg.Service.Listen = "192.168.10.1:55358"
	cfg.Service.AllowedNetworks = []string{"192.168.10.0/24", "127.0.0.0/8"}
	cfg.Rules = []dr.Rule{{ID: "test", Match: "suffix", Domain: "2ip.io", Upstream: cfg.Upstreams[0].ID}}
	zones, err := nativeZonesForConfig(cfg)
	if err != nil || len(zones) != 1 || zones[0].Domain != "2ip.io" {
		t.Fatalf("unexpected scoped plan: %v %v", zones, err)
	}
	cfg.Rules = nil
	if _, err := nativeZonesForConfig(cfg); err == nil {
		t.Fatal("enabled a global registration with no domain lists")
	}
	cfg.Rules = []dr.Rule{{ID: "test", Match: "suffix", Domain: "2ip.io", Upstream: cfg.Upstreams[0].ID}}
	cfg.Upstreams[0].Address = "192.168.10.1:53"
	if _, err := nativeZonesForConfig(cfg); err == nil {
		t.Fatal("accepted a loop through the router's DNS Proxy")
	}
}

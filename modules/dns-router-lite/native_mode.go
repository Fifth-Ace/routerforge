package lite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
)

type nativeZone struct {
	Listen string `json:"listen"`
	Domain string `json:"domain"`
	Proof  string `json:"proof"`
}

type nativeMode struct {
	Enabled bool         `json:"enabled"`
	Owned   []nativeZone `json:"owned"`
	Pending *nativeZone  `json:"pending,omitempty"`
}

type nativeServer struct {
	Endpoint string
	Domain   string
	Proof    string
}

func validNativeZone(zone nativeZone) bool {
	host, port, err := net.SplitHostPort(zone.Listen)
	ip := net.ParseIP(host)
	n, portErr := strconv.Atoi(port)
	return err == nil && portErr == nil && n > 1023 && n <= 65535 && ip.To4() != nil &&
		ip.IsPrivate() && zone.Listen == net.JoinHostPort(ip.String(), strconv.Itoa(n)) &&
		dr.ValidScopedNativeZone(zone.Domain) && !localName(zone.Domain)
}

func (m *Manager) loadNativeMode() (nativeMode, error) {
	var state nativeMode
	err := readState(m.Path+".native-mode.json", &state, 256<<10)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if len(state.Owned) > 126 || (state.Pending != nil && !validNativeZone(*state.Pending)) {
		return state, errors.New("invalid Keenetic DNS ownership state")
	}
	for _, zone := range state.Owned {
		if !validNativeZone(zone) || zone.Proof == "" {
			return state, errors.New("invalid Keenetic DNS ownership record")
		}
	}
	return state, nil
}

func (m *Manager) saveNativeMode(state nativeMode) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err = atomicFile(m.Path+".native-mode.json", data); err != nil {
		return err
	}
	m.mu.Lock()
	snapshot := state
	snapshot.Owned = slices.Clone(state.Owned)
	if state.Pending != nil {
		pending := *state.Pending
		snapshot.Pending = &pending
	}
	m.native = snapshot
	if m.engine != nil {
		m.engine.nativeIngress.Store(state.Enabled || len(state.Owned) != 0 || state.Pending != nil)
	}
	m.mu.Unlock()
	return nil
}

func nativeZonesForConfig(cfg dr.Config) ([]nativeZone, error) {
	if cfg.Service == nil {
		return nil, errors.New("configure the DNS service first")
	}
	host, _, err := net.SplitHostPort(cfg.Service.Listen)
	if err != nil {
		return nil, err
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	local := map[string]bool{host: true}
	for _, address := range addrs {
		ip, _, err := net.ParseCIDR(address.String())
		if err == nil {
			local[ip.String()] = true
		}
	}
	used, err := usedUpstreams(cfg)
	if err != nil {
		return nil, err
	}
	for _, upstream := range cfg.Upstreams {
		if !used[upstream.ID] {
			continue
		}
		server, _, _ := net.SplitHostPort(upstream.Address)
		ip := net.ParseIP(server)
		if ip == nil || ip.IsLoopback() || local[ip.String()] || upstream.Transport == "native" {
			return nil, fmt.Errorf("Keenetic integration requires a non-local upstream: %s", upstream.ID)
		}
		for _, raw := range upstream.BootstrapIPs {
			ip := net.ParseIP(raw)
			if ip == nil || ip.IsLoopback() || local[ip.String()] {
				return nil, fmt.Errorf("Keenetic integration requires non-local bootstrap IPs: %s", upstream.ID)
			}
		}
	}
	cfg.Listener = &dr.ListenerConfig{Mode: "lan", Listen: cfg.Service.Listen, AllowedClients: []string{host, "127.0.0.1"}}
	domains, err := dr.ScopedNativeZones(cfg)
	if err != nil {
		return nil, err
	}
	wanted := make([]nativeZone, 0, len(domains))
	for _, domain := range domains {
		zone := nativeZone{Listen: cfg.Service.Listen, Domain: domain.Domain}
		if !validNativeZone(zone) {
			return nil, fmt.Errorf("unsafe Keenetic DNS zone: %s", domain.Domain)
		}
		wanted = append(wanted, zone)
	}
	return wanted, nil
}

func readNativeServers(ctx context.Context, executor dr.NDMCExecutorM) ([]nativeServer, error) {
	snapshot, err := dr.NativeNameServerSnapshot(ctx, executor)
	if err != nil {
		return nil, err
	}
	var inventory struct {
		Server []json.RawMessage `json:"server"`
	}
	if err = json.Unmarshal([]byte(snapshot), &inventory); err != nil {
		return nil, err
	}
	servers := make([]nativeServer, 0, len(inventory.Server))
	for _, raw := range inventory.Server {
		var row struct {
			Address, Domain string
			Port            int
		}
		if err = json.Unmarshal(raw, &row); err != nil || row.Address == "" || row.Port < 0 || row.Port > 65535 {
			return nil, errors.New("invalid Keenetic DNS inventory entry")
		}
		servers = append(servers, nativeServer{net.JoinHostPort(row.Address, strconv.Itoa(row.Port)), strings.TrimSuffix(strings.ToLower(row.Domain), "."), string(raw)})
	}
	return servers, nil
}

func nativeMatch(servers []nativeServer, zone nativeZone) []nativeServer {
	var matches []nativeServer
	for _, row := range servers {
		if row.Endpoint == zone.Listen && row.Domain == zone.Domain {
			matches = append(matches, row)
		}
	}
	return matches
}

func (m *Manager) syncNative(ctx context.Context, wanted []nativeZone) error {
	m.mu.Lock()
	state := m.native
	state.Owned = slices.Clone(state.Owned)
	executor := m.nativeExecutor
	m.mu.Unlock()
	if !state.Enabled && len(state.Owned) == 0 && state.Pending == nil && len(wanted) == 0 {
		return nil
	}
	if executor == nil {
		executor = dr.NewRealNDMCM()
	}
	servers, err := readNativeServers(ctx, executor)
	if err != nil {
		return err
	}
	if state.Pending != nil {
		if len(nativeMatch(servers, *state.Pending)) != 0 {
			return fmt.Errorf("ownership uncertain after interrupted registration: %s", state.Pending.Domain)
		}
		state.Pending = nil
		if err = m.saveNativeMode(state); err != nil {
			return err
		}
	}
	owned := map[string]bool{}
	for _, zone := range state.Owned {
		matches := nativeMatch(servers, zone)
		if len(matches) > 1 || (len(matches) == 1 && matches[0].Proof != zone.Proof) {
			return fmt.Errorf("Keenetic DNS entry changed outside RouterForge: %s", zone.Domain)
		}
		if len(matches) == 1 {
			owned[zone.Proof] = true
		}
	}
	for _, zone := range wanted {
		for _, row := range servers {
			if owned[row.Proof] {
				continue
			}
			if (row.Domain == "" && row.Endpoint == zone.Listen) || (row.Domain != "" &&
				(row.Domain == zone.Domain || strings.HasSuffix(row.Domain, "."+zone.Domain) || strings.HasSuffix(zone.Domain, "."+row.Domain))) {
				return fmt.Errorf("Keenetic DNS entry conflicts with %s", zone.Domain)
			}
		}
	}
	for i := len(state.Owned) - 1; i >= 0; i-- {
		zone := state.Owned[i]
		if owned[zone.Proof] && slices.ContainsFunc(wanted, func(next nativeZone) bool { return next.Listen == zone.Listen && next.Domain == zone.Domain }) {
			continue
		}
		if owned[zone.Proof] {
			servers, err = readNativeServers(ctx, executor)
			if err != nil {
				return err
			}
			matches := nativeMatch(servers, zone)
			if len(matches) > 1 || (len(matches) == 1 && matches[0].Proof != zone.Proof) {
				return fmt.Errorf("ownership changed before removing %s", zone.Domain)
			}
			if len(matches) == 1 {
				if _, err = executor.Command(ctx, "no ip name-server "+zone.Listen+" "+zone.Domain); err != nil {
					return err
				}
				servers, err = readNativeServers(ctx, executor)
				if err != nil || len(nativeMatch(servers, zone)) != 0 {
					return fmt.Errorf("could not verify removal of %s: %v", zone.Domain, err)
				}
			}
		}
		state.Owned = slices.Delete(state.Owned, i, i+1)
		if err = m.saveNativeMode(state); err != nil {
			return err
		}
	}
	for _, zone := range wanted {
		if slices.ContainsFunc(state.Owned, func(entry nativeZone) bool { return entry.Listen == zone.Listen && entry.Domain == zone.Domain }) {
			continue
		}
		servers, err = readNativeServers(ctx, executor)
		if err != nil {
			return err
		}
		if len(nativeMatch(servers, zone)) != 0 {
			return fmt.Errorf("Keenetic DNS entry appeared before registering %s", zone.Domain)
		}
		state.Pending = &zone
		if err = m.saveNativeMode(state); err != nil {
			return err
		}
		if _, err = executor.Command(ctx, "ip name-server "+zone.Listen+" "+zone.Domain); err != nil {
			return err
		}
		servers, err = readNativeServers(ctx, executor)
		matches := nativeMatch(servers, zone)
		if err != nil || len(matches) != 1 {
			return fmt.Errorf("could not verify registration of %s: %v", zone.Domain, err)
		}
		zone.Proof = matches[0].Proof
		state.Owned = append(state.Owned, zone)
		state.Pending = nil
		if err = m.saveNativeMode(state); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) reconcileNative(cfg dr.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return m.reconcileNativeContext(ctx, cfg)
}

func (m *Manager) reconcileNativeContext(ctx context.Context, cfg dr.Config) (result error) {
	m.mu.Lock()
	enabled, engine := m.native.Enabled, m.engine
	m.mu.Unlock()
	if cfg.Service != nil || !enabled {
		defer func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if result != nil {
				m.nativeError = result.Error()
				m.nativeRetries++
			} else {
				m.nativeError = ""
				m.nativeRetries = 0
			}
		}()
	}
	var wanted []nativeZone
	if enabled && cfg.Service != nil {
		if engine == nil {
			return errors.New("start DNS before registering Keenetic zones")
		}
		var err error
		wanted, err = nativeZonesForConfig(cfg)
		if err != nil {
			return err
		}
		host, _, _ := net.SplitHostPort(cfg.Service.Listen)
		if err = engine.GateReady(ctx, cfg.Service.Listen, GatePlan{Families: []GateFamily{{Family: "inet", Prefixes: []string{host + "/32", "127.0.0.1/32"}}}}); err != nil {
			return err
		}
	}
	return m.syncNative(ctx, wanted)
}

func (m *Manager) setNativeMode(enabled bool, cfg dr.Config) error {
	m.mu.Lock()
	state := m.native
	m.mu.Unlock()
	if !enabled && !state.Enabled && len(state.Owned) == 0 && state.Pending == nil {
		return nil
	}
	if enabled {
		if _, err := nativeZonesForConfig(cfg); err != nil {
			return err
		}
	}
	state.Enabled = enabled
	if err := m.saveNativeMode(state); err != nil {
		return err
	}
	err := m.reconcileNative(cfg)
	if err != nil && enabled {
		return errors.Join(err, m.reconcileNative(dr.Config{}))
	}
	return err
}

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
	Enabled      bool         `json:"enabled"`
	Owned        []nativeZone `json:"owned"`
	PendingBatch []nativeZone `json:"pending_batch,omitempty"`
	Pending      *nativeZone  `json:"pending,omitempty"`
}

func (s nativeMode) configured() bool {
	return s.Enabled || len(s.Owned) != 0 || s.Pending != nil || len(s.PendingBatch) != 0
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
	err := readState(m.Path+".native-mode.json", &state, nativeStateBytes)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if state.Pending != nil && !validNativeZone(*state.Pending) {
		return state, errors.New("invalid Keenetic DNS ownership state")
	}
	for _, zone := range state.PendingBatch {
		if !validNativeZone(zone) || zone.Proof != "" {
			return state, errors.New("invalid pending Keenetic DNS record")
		}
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
	if len(data) > nativeStateBytes {
		return errors.New("Keenetic DNS ownership state exceeds byte budget")
	}
	if err = atomicFile(m.Path+".native-mode.json", data); err != nil {
		return err
	}
	m.mu.Lock()
	snapshot := state
	snapshot.Owned = slices.Clone(state.Owned)
	snapshot.PendingBatch = slices.Clone(state.PendingBatch)
	if state.Pending != nil {
		pending := *state.Pending
		snapshot.Pending = &pending
	}
	m.native = snapshot
	if m.engine != nil {
		m.engine.nativeIngress.Store(state.configured())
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

const nativeBatchSize = 128
const nativeStateBytes = 32 << 20

func nativeKey(zone nativeZone) string { return zone.Listen + " " + zone.Domain }

func nativeInventoryIndex(servers []nativeServer) map[string][]nativeServer {
	index := make(map[string][]nativeServer, len(servers))
	for _, row := range servers {
		key := nativeKey(nativeZone{Listen: row.Endpoint, Domain: row.Domain})
		index[key] = append(index[key], row)
	}
	return index
}

func checkNativeConflicts(servers []nativeServer, owned []nativeZone, wanted []nativeZone) error {
	proofs := make(map[string]int, len(owned))
	for _, zone := range owned {
		proofs[zone.Proof]++
	}
	domains, parents, global := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, row := range servers {
		if proofs[row.Proof] > 0 {
			proofs[row.Proof]--
			continue
		}
		if row.Domain == "" {
			global[row.Endpoint] = true
			continue
		}
		domains[row.Domain] = true
		for domain := row.Domain; ; {
			_, parent, ok := strings.Cut(domain, ".")
			if !ok {
				break
			}
			parents[parent] = true
			domain = parent
		}
	}
	for _, zone := range wanted {
		conflict := global[zone.Listen] || parents[zone.Domain]
		for domain := zone.Domain; domain != ""; {
			conflict = conflict || domains[domain]
			_, domain, _ = strings.Cut(domain, ".")
		}
		if conflict {
			return fmt.Errorf("Keenetic DNS entry conflicts with %s", zone.Domain)
		}
	}
	return nil
}

// Remove only entries with the exact recorded inventory proof. Verify the
// resulting inventory before dropping any ownership records.
func (m *Manager) removeNative(ctx context.Context, executor dr.NDMCExecutorM, state *nativeMode, zones []nativeZone) error {
	var failures error
	for batch := range slices.Chunk(zones, nativeBatchSize) {
		servers, err := readNativeServers(ctx, executor)
		if err != nil {
			return errors.Join(failures, err)
		}
		index := nativeInventoryIndex(servers)
		var failure error
		for i := len(batch) - 1; i >= 0; i-- {
			zone := batch[i]
			matches := index[nativeKey(zone)]
			if len(matches) == 0 {
				continue
			}
			if len(matches) != 1 || matches[0].Proof != zone.Proof {
				failure = errors.Join(failure, fmt.Errorf("ownership changed before removing %s", zone.Domain))
				continue
			}
			if _, err = executor.Command(ctx, "no ip name-server "+nativeKey(zone)); err != nil {
				failure = errors.Join(failure, fmt.Errorf("remove %s: %w", zone.Domain, err))
			}
		}
		servers, err = readNativeServers(ctx, executor)
		if err != nil {
			return errors.Join(failures, failure, err)
		}
		index = nativeInventoryIndex(servers)
		removed := make(map[string]bool, len(batch))
		for _, zone := range batch {
			key := nativeKey(zone)
			if len(index[key]) == 0 {
				removed[key] = true
			} else if failure == nil {
				failure = fmt.Errorf("could not verify removal of %s", zone.Domain)
			}
		}
		state.Owned = slices.DeleteFunc(state.Owned, func(zone nativeZone) bool { return removed[nativeKey(zone)] })
		if err = m.saveNativeMode(*state); err != nil {
			return errors.Join(failures, failure, err)
		}
		failures = errors.Join(failures, failure)
	}
	return failures
}

func (m *Manager) syncNative(ctx context.Context, wanted []nativeZone) (result error) {
	m.mu.Lock()
	state := m.native
	state.Owned = slices.Clone(state.Owned)
	executor := m.nativeExecutor
	m.mu.Unlock()
	if !state.Enabled && len(state.Owned) == 0 && state.Pending == nil && len(state.PendingBatch) == 0 && len(wanted) == 0 {
		return nil
	}
	if executor == nil {
		executor = dr.NewScopedNDMC()
	}
	servers, err := readNativeServers(ctx, executor)
	if err != nil {
		return err
	}
	index := nativeInventoryIndex(servers)
	if state.Pending != nil {
		state.PendingBatch = append(slices.Clone(state.PendingBatch), *state.Pending)
	}
	for _, zone := range state.PendingBatch {
		if len(index[nativeKey(zone)]) != 0 {
			return fmt.Errorf("ownership uncertain after interrupted registration: %s", zone.Domain)
		}
	}
	if state.Pending != nil || len(state.PendingBatch) != 0 {
		state.Pending, state.PendingBatch = nil, nil
		if err = m.saveNativeMode(state); err != nil {
			return err
		}
	}
	existing := make(map[string]bool, len(state.Owned))
	for _, zone := range state.Owned {
		key := nativeKey(zone)
		matches := index[key]
		if len(wanted) > 0 && (len(matches) > 1 || (len(matches) == 1 && matches[0].Proof != zone.Proof)) {
			return fmt.Errorf("Keenetic DNS entry changed outside RouterForge: %s", zone.Domain)
		}
		existing[key] = len(matches) == 1
	}
	if err = checkNativeConflicts(servers, state.Owned, wanted); err != nil {
		return err
	}
	desired := make(map[string]bool, len(wanted))
	var missing, stale []nativeZone
	for _, zone := range wanted {
		key := nativeKey(zone)
		desired[key] = true
		if !existing[key] {
			missing = append(missing, zone)
		}
	}
	for _, zone := range state.Owned {
		if !desired[nativeKey(zone)] {
			stale = append(stale, zone)
		}
	}
	// A persisted owned entry missing from the router will be registered again.
	state.Owned = slices.DeleteFunc(state.Owned, func(zone nativeZone) bool {
		key := nativeKey(zone)
		return desired[key] && !existing[key]
	})
	var added []nativeZone
	registering := true
	defer func() {
		if result != nil && registering && len(added) > 0 {
			// A rejected command or a canceled HTTP request must not cancel rollback.
			rollback, cancel := context.WithTimeout(context.Background(), nativeOperationBudget(len(added)))
			defer cancel()
			result = errors.Join(result, m.removeNative(rollback, executor, &state, added))
		}
	}()
	for batch := range slices.Chunk(missing, nativeBatchSize) {
		servers, err = readNativeServers(ctx, executor)
		if err != nil {
			return err
		}
		if err = checkNativeConflicts(servers, state.Owned, batch); err != nil {
			return err
		}
		state.PendingBatch = batch
		if err = m.saveNativeMode(state); err != nil {
			return err
		}
		accepted := 0
		var failure error
		for _, zone := range batch {
			if _, err = executor.Command(ctx, "ip name-server "+nativeKey(zone)); err != nil {
				failure = fmt.Errorf("register %s: %w", zone.Domain, err)
				break
			}
			accepted++
		}
		// Read even after request cancellation so a confirmed prefix can be rolled back.
		verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		servers, err = readNativeServers(verify, executor)
		cancel()
		if err != nil {
			return errors.Join(failure, err)
		}
		index = nativeInventoryIndex(servers)
		var uncertain []nativeZone
		for i, zone := range batch {
			matches := index[nativeKey(zone)]
			switch {
			case i < accepted && len(matches) == 1:
				zone.Proof = matches[0].Proof
				added = append(added, zone)
				state.Owned = append(state.Owned, zone)
			case len(matches) != 0:
				uncertain = append(uncertain, zone)
				if failure == nil {
					failure = fmt.Errorf("ownership uncertain after registration: %s", zone.Domain)
				}
			case i < accepted && failure == nil:
				failure = fmt.Errorf("Keenetic did not register %s", zone.Domain)
			}
		}
		state.PendingBatch = uncertain
		if err = m.saveNativeMode(state); err != nil {
			return errors.Join(failure, err)
		}
		if failure != nil {
			return failure
		}
	}
	registering = false
	return m.removeNative(ctx, executor, &state, stale)
}
func (m *Manager) reconcileNative(cfg dr.Config) error {
	m.mu.Lock()
	count := len(m.native.Owned)
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), nativeOperationBudget(count+len(cfg.Rules)))
	defer cancel()
	return m.reconcileNativeContext(ctx, cfg)
}

func nativeOperationBudget(count int) time.Duration {
	return 25*time.Second + time.Duration(count)*2*time.Second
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
	if !enabled && !state.configured() {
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
	return m.reconcileNative(cfg)
}

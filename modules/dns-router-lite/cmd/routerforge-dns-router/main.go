package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	lite "github.com/Fifth-Ace/routerforge/modules/dns-router-lite"
	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
)

var version = "dev"

func apiClient(socket string) *http.Client {
	return &http.Client{Timeout: 35 * time.Second, Transport: &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect forbidden") }}
}
func getJSON(client *http.Client, path string, dst any) error {
	r, e := client.Get("http://rf-dns/v1/" + path)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("API status %d", r.StatusCode)
	}
	d := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if e = d.Decode(dst); e != nil {
		return e
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("invalid API response")
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, "STATE: FAIL /", e)
		os.Exit(1)
	}
}
func run() error {
	config := flag.String("config", "/opt/etc/routerforge/dns-router/config.json", "configuration")
	socket := flag.String("socket", "/opt/var/run/routerforge-dns-router.sock", "management socket")
	ui := flag.String("ui", "/opt/share/routerforge/modules/dns-router/ui", "UI directory")
	serve := flag.Bool("serve", false, "serve management; resume only explicitly enabled DNS")
	ver := flag.Bool("version", false, "version")
	evaluate := flag.String("evaluate", "", "offline policy evaluation")
	control := flag.String("service-control", "", "control independent DNS through its Unix socket")
	verify := flag.String("verify-dns", "", "verify direct or system DNS destination IP:port using per-query attribution")
	status := flag.Bool("service-status", false, "read service status through Unix socket")
	startupProbe := flag.Bool("startup-status", false, "read verified startup readiness through Unix socket")
	upgrade := flag.Bool("upgrade-precheck", false, "read-only check that no legacy/owned client DNS is connected before package upgrade")
	supervise := flag.Bool("supervise", false, "supervise the management process and preserve ON/OFF across crashes")
	gateNotify := flag.Bool("gate-notify", false, "notify the running controller of a netfilter reload")
	prepareUpgrade := flag.Bool("prepare-upgrade", false, "preserve verified legacy intent before old prerm executes")
	offlineStop := flag.Bool("offline-stop", false, "persist OFF only after acquiring exclusive controller process locks")
	restoreMirror := flag.Bool("restore-upgrade-snapshot", false, "restore the legacy applied snapshot for explicit rollback")
	flag.Parse()
	if *ver {
		fmt.Println(version)
		return nil
	}
	if *startupProbe {
		client := apiClient(*socket)
		client.Timeout = 2 * time.Second
		var startup startupStatus
		if e := getJSON(client, "startup", &startup); e != nil {
			return e
		}
		state, e := checkedStartupState(startup, version)
		if e != nil {
			return e
		}
		if state == "READY" {
			var live startupServiceStatus
			if e = getJSON(client, "service/status", &live); e != nil {
				return e
			}
			if !live.ready() {
				state = "DEGRADED"
			}
		}
		fmt.Println(state)
		return nil
	}
	if *supervise {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		return lite.RunSupervised(ctx, *config, *socket, *ui)
	}
	if *restoreMirror {
		return lite.RestoreUpgradeMirror(*config)
	}
	if *offlineStop {
		return lite.StopOffline(*config, *socket)
	}
	if *control != "" || *verify != "" || *status || *upgrade || *gateNotify || *prepareUpgrade {
		client := apiClient(*socket)
		var health struct {
			Component string `json:"component"`
		}
		if e := getJSON(client, "health", &health); e != nil {
			return e
		}
		if health.Component != "dns-router" {
			return errors.New("wrong API identity")
		}
		if *prepareUpgrade {
			var evidence lite.UpgradeEvidence
			if e := getJSON(client, "service/status", &evidence); e != nil {
				return e
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			state, e := lite.NewGateManager().PrepareLegacyUpgrade(ctx, *config, evidence)
			cancel()
			if e != nil {
				return e
			}
			return json.NewEncoder(os.Stdout).Encode(struct {
				lite.Intent
				Coverage string `json:"coverage"`
			}{state, "preparation only; IPv6 link-local sources excluded; no IPv4/IPv6 E2E verified"})
		}
		if *gateNotify {
			body := bytes.NewBufferString(`{"operation":"notify"}`)
			req, _ := http.NewRequest("POST", "http://rf-dns/v1/service/gate/control", body)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-RouterForge-Action", "service-control")
			r, e := client.Do(req)
			if e != nil {
				return e
			}
			defer r.Body.Close()
			if r.StatusCode != 200 {
				return fmt.Errorf("controller notification: HTTP %d", r.StatusCode)
			}
			return nil
		}
		if *upgrade {
			var owner struct {
				State string `json:"state"`
			}
			if e := getJSON(client, "keenetic/managed-ownership/status", &owner); e != nil {
				return e
			}
			if owner.State != "disabled" {
				return fmt.Errorf("disable old P10 DNS before upgrade: %s", owner.State)
			}
			var s struct {
				Connection struct {
					State string `json:"state"`
				} `json:"connection"`
			}
			e := getJSON(client, "service/status", &s)
			if e == nil && s.Connection.State != "disconnected" {
				return errors.New("disconnect the owned test client before upgrade")
			}
			if e != nil && e.Error() != "API status 404" {
				return e
			}
			fmt.Println("UPGRADE_PRECHECK: PASS / no owned Keenetic DNS connection")
			return nil
		}
		if *status {
			var s map[string]any
			if e := getJSON(client, "service/status", &s); e != nil {
				return e
			}
			return json.NewEncoder(os.Stdout).Encode(s)
		}

		if *control == "stop" || *control == "maintenance" {
			body, _ := json.Marshal(map[string]string{"operation": *control})
			req, _ := http.NewRequest("POST", "http://rf-dns/v1/service/control", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-RouterForge-Action", "service-control")
			r, e := client.Do(req)
			if e != nil {
				return e
			}
			defer r.Body.Close()
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			if r.StatusCode != 200 {
				return fmt.Errorf("service control: %s", b)
			}
			fmt.Println(string(b))
			return nil
		}
		var stored struct {
			Config   dr.Config `json:"config"`
			Revision string    `json:"revision"`
		}
		if e := getJSON(client, "config", &stored); e != nil {
			return e
		}
		if *verify != "" {
			return verifyDNS(client, stored.Config, stored.Revision, *verify)
		}
		if *control != "start" && *control != "apply" && *control != "stop" && *control != "maintenance" {
			return errors.New("invalid service operation")
		}
		body, _ := json.Marshal(map[string]string{"operation": *control})
		req, _ := http.NewRequest("POST", "http://rf-dns/v1/service/control", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-RouterForge-Action", "service-control")
		req.Header.Set("If-Match", "\""+stored.Revision+"\"")
		r, e := client.Do(req)
		if e != nil {
			return e
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if r.StatusCode != 200 {
			return fmt.Errorf("service control: %s", b)
		}
		fmt.Println(string(b))
		return nil
	}
	preManagement := time.Now()
	stageBegan := time.Now()
	store := dr.NewConfigStore(*config)
	c, _, e := store.Load()
	if *serve {
		log.Printf("RF_DNS_STARTUP: CONFIG_LOAD elapsed_ms=%d ok=%t", time.Since(stageBegan).Milliseconds(), e == nil)
	}
	if e != nil && !*serve {
		return e
	}
	if e != nil {
		log.Printf("saved draft invalid; management and verified applied snapshot remain independent: %v", e)
	}
	if *evaluate != "" {
		engine, e := dr.Compile(c)
		if e != nil {
			return e
		}
		d, e := engine.EvaluateDNSQuestion(*evaluate)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(d)
	}
	if !*serve {
		fmt.Printf("CONFIG_PASS: %d rules; %d upstreams; no listeners opened\n", len(c.Rules), len(c.Upstreams))
		return nil
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(48 << 20)
	}
	stageBegan = time.Now()
	release, e := lite.AcquireProcessLock(*config + ".daemon.lock")
	log.Printf("RF_DNS_STARTUP: DAEMON_LOCK elapsed_ms=%d ok=%t", time.Since(stageBegan).Milliseconds(), e == nil)
	if e != nil {
		return e
	}
	defer release()
	stageBegan = time.Now()
	e = lite.RecoverOwnedSocket(*socket)
	log.Printf("RF_DNS_STARTUP: SOCKET_RECOVERY elapsed_ms=%d ok=%t", time.Since(stageBegan).Milliseconds(), e == nil)
	if e != nil {
		return e
	}
	stageBegan = time.Now()
	manager := &lite.Manager{Store: store, Path: *config, Profile: &lite.ProfileManager{Path: *config + ".profile-state.json", Executor: dr.NewRealNDMCM()}, Gate: lite.NewGateManager(), Health: lite.NewUpstreamHealthTracker()}
	defer manager.Close()
	defer manager.Gate.Close()
	if !filepath.IsAbs(*socket) {
		return errors.New("absolute Unix socket required")
	}
	if _, e = os.Lstat(*socket); e == nil {
		return errors.New("management socket already exists")
	} else if !os.IsNotExist(e) {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(*socket), 0700); e != nil {
		return e
	}
	mask := syscall.Umask(0077)
	listener, e := net.Listen("unix", *socket)
	syscall.Umask(mask)
	if e != nil {
		return e
	}
	defer listener.Close()
	defer os.Remove(*socket)
	if e = os.Chmod(*socket, 0600); e != nil {
		return e
	}
	if e = lite.RecordSocketOwner(*socket); e != nil {
		return e
	}
	defer os.Remove(*socket + ".owner.json")
	api := dr.NewAPI(store, *ui)
	api.Service = manager
	api.LedgerO = dr.NewLedgerStoreO(*config + ".managed-state.json")
	gate := &startupGate{next: api.Handler(), build: version}
	server := &http.Server{Handler: gate, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Printf("RF_DNS_STARTUP: MANAGEMENT_SETUP elapsed_ms=%d", time.Since(stageBegan).Milliseconds())
	log.Printf("RF_DNS_STARTUP: PRE_MANAGEMENT elapsed_ms=%d", time.Since(preManagement).Milliseconds())
	log.Print("RF_DNS_STARTUP: MANAGEMENT_BOUND / STARTING")
	began := time.Now()
	resumeErr := manager.Resume()
	log.Printf("RF_DNS_STARTUP: RESUME elapsed_ms=%d ok=%t", time.Since(began).Milliseconds(), resumeErr == nil)
	if resumeErr != nil {
		log.Printf("DNS resume failed; management remains available: %v", resumeErr)
	}
	began = time.Now()
	var profileErr error
	if ctx.Err() == nil {
		profileCtx, cancelProfile := context.WithTimeout(ctx, 15*time.Second)
		profileErr = manager.Profile.Reconcile(profileCtx)
		cancelProfile()
		log.Printf("RF_DNS_STARTUP: PROFILE elapsed_ms=%d ok=%t", time.Since(began).Milliseconds(), profileErr == nil)
		if profileErr != nil {
			log.Printf("DNS client connection needs inspection: %v", profileErr)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	gate.complete(resumeErr, profileErr)
	log.Printf("RF_DNS_STARTUP: RESTORE_COMPLETE ok=%t", resumeErr == nil && profileErr == nil)
	go manager.RunDeviceDiscovery(ctx)
	go manager.RunHealthChecks(ctx)
	go manager.RunController(ctx)
	go dr.RunManagedListUpdater(ctx, store, nil, log.Printf) // opt-in URL refresh updates the draft; runtime Apply stays explicit
	e = <-served
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}

func verifyDNS(client *http.Client, c dr.Config, revision, destination string) error {
	policy, e := dr.Compile(c)
	if e != nil {
		return e
	}
	if c.Service == nil {
		return errors.New("independent DNS is not configured")
	}
	var status struct {
		Active   bool   `json:"active"`
		Revision string `json:"applied_revision"`
	}
	if e = getJSON(client, "service/status", &status); e != nil {
		return e
	}
	if !status.Active || status.Revision != revision {
		return errors.New("exact saved configuration is not active")
	}
	_, _, e = net.SplitHostPort(destination)
	if e != nil {
		return e
	}
	type sample struct{ name, assigned string }
	samples := []sample{}
	seen := map[string]bool{}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return e
	}
	prefix := "rfdiag-" + hex.EncodeToString(nonce[:])
	for _, r := range c.Rules {
		if r.Match != "suffix" || seen[r.Upstream] {
			continue
		}
		name := prefix + "." + r.Domain
		d, e := policy.EvaluateDNSQuestion(name)
		if e == nil && d.Upstream == r.Upstream {
			samples = append(samples, sample{name, r.Upstream})
			seen[r.Upstream] = true
		}
	}
	defaultName := prefix + ".invalid"
	d, _ := policy.EvaluateDNSQuestion(defaultName)
	if d.Matched {
		return errors.New("diagnostic default name is covered by a rule")
	}
	samples = append(samples, sample{defaultName, c.Service.DefaultUpstream})
	fmt.Println("=== PRECHECK / DNS SERVICE E2E ===")
	fmt.Println("DESTINATION:", destination)
	fmt.Println("EXACT_REVISION:", revision)
	for _, s := range samples {
		for _, network := range []string{"udp", "tcp"} {
			name := network + "." + s.name
			q := new(dns.Msg)
			q.SetQuestion(name+".", dns.TypeA)
			a, _, er := (&dns.Client{Net: network, Timeout: 5 * time.Second}).Exchange(q, destination)
			if er != nil {
				return er
			}
			if a.Truncated || (a.Rcode != dns.RcodeSuccess && a.Rcode != dns.RcodeNameError) {
				return fmt.Errorf("DNS negative/failure response for %s", name)
			}
			var trace struct {
				Traces []lite.Trace `json:"traces"`
			}
			if er = getJSON(client, "service/traces?name="+name, &trace); er != nil {
				return er
			}
			proved := false
			for _, t := range trace.Traces {
				if t.Name == name && t.Type == dns.TypeA && t.Assigned == s.assigned && t.Used == s.assigned && t.Success && !t.Cache && t.RCode == a.Rcode {
					proved = true
				}
			}
			if !proved {
				return fmt.Errorf("ROUTE_NOT_PROVEN %s %s expected=%s", network, name, s.assigned)
			}
			fmt.Printf("ROUTE: PASS / %s / %s / %s\n", network, name, s.assigned)
		}
	}
	var after struct {
		Active   bool   `json:"active"`
		Revision string `json:"applied_revision"`
	}
	if e = getJSON(client, "service/status", &after); e != nil {
		return e
	}
	if !after.Active || after.Revision != revision {
		return errors.New("DNS state changed during verification")
	}
	fmt.Println("=== RESULT ===")
	fmt.Println("STATE: PASS / tested DNS paths and sampled upstreams")
	if strings.TrimSpace(destination) == c.Service.Listen {
		fmt.Println("SCOPE: DIRECT_SERVICE_ONLY / client profile and router:53 are not proven")
	}
	return nil
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const alertDeliveryPath = "/opt/etc/routerforge/alert-delivery.json"

type alertDeliveryConfig struct {
	Revision     int64  `json:"revision"`
	Telegram     bool   `json:"telegram"`
	Token        string `json:"token"`
	Chat         string `json:"chat"`
	Webhook      bool   `json:"webhook"`
	URL          string `json:"url"`
	CriticalOnly bool   `json:"critical_only"`
	Recovery     bool   `json:"recovery"`
}

var alertBotToken = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,100}$`)
var alertChatID = regexp.MustCompile(`^-?[0-9]{1,20}$`)
var alertDNSHost = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func alertWebhookURL(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 1024 || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.Port() != "" && u.Port() != "443" || !alertDNSHost.MatchString(u.Hostname()) || !strings.Contains(u.Hostname(), ".") || net.ParseIP(u.Hostname()) != nil || strings.HasSuffix(strings.ToLower(u.Hostname()), ".local") {
		return nil, errors.New("invalid public HTTPS webhook")
	}
	return u, nil
}
func (c alertDeliveryConfig) validate() error {
	if c.Revision < 1 || c.Revision >= 1<<53-1 {
		return errors.New("revision")
	}
	if c.Telegram {
		if !alertBotToken.MatchString(c.Token) || !alertChatID.MatchString(c.Chat) {
			return errors.New("Telegram credentials")
		}
	} else if c.Token != "" || c.Chat != "" {
		return errors.New("disabled Telegram must have empty credentials")
	}
	if c.Webhook {
		if _, e := alertWebhookURL(c.URL); e != nil {
			return e
		}
	} else if c.URL != "" {
		return errors.New("disabled webhook must have empty URL")
	}
	return nil
}

var blockedAlertNetworks = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("224.0.0.0/3")}

func alertPublicIP(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() {
		return false
	}
	for _, p := range blockedAlertNetworks {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}
func alertDeliveryClient() *http.Client {
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: 16384, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, e := net.SplitHostPort(addr)
		if e != nil || port != "443" {
			return nil, errors.New("destination rejected")
		}
		ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		if e != nil || len(ips) == 0 || len(ips) > 32 {
			return nil, errors.New("destination resolution failed")
		}
		for _, ip := range ips {
			if !alertPublicIP(ip) {
				return nil, errors.New("destination rejected")
			}
		}
		local, e := net.InterfaceAddrs()
		if e != nil {
			return nil, errors.New("local destination check failed")
		}
		for _, addr := range local {
			hostIP, _, parseErr := net.ParseCIDR(addr.String())
			if parseErr != nil {
				continue
			}
			for _, ip := range ips {
				if hostIP.Equal(net.IP(ip.AsSlice())) {
					return nil, errors.New("local destination rejected")
				}
			}
		}
		d := net.Dialer{Timeout: 4 * time.Second}
		return d.DialContext(ctx, "tcp4", net.JoinHostPort(ips[0].String(), port))
	}}
	return &http.Client{Transport: tr, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func loadAlertDelivery(path string) (alertDeliveryConfig, error) {
	c := alertDeliveryConfig{Revision: 1, CriticalOnly: true}
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return c, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > managedAlertsLimit {
		return c, errors.New("unsafe notification config")
	}
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(st, actual) {
		return c, errors.New("config identity")
	}
	c = alertDeliveryConfig{}
	if e = decodeManagedAlertJSON(f, &c); e != nil {
		return c, e
	}
	return c, c.validate()
}
func saveAlertDelivery(path string, c alertDeliveryConfig) error {
	if e := c.validate(); e != nil {
		return e
	}
	p, e := os.Lstat(filepath.Dir(path))
	if e != nil || !p.IsDir() || p.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe directory")
	}
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
			return errors.New("unsafe config")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		return e
	}
	return safety.WriteFileAtomic(path, append(b, '\n'), 0600)
}

type alertDeliveryMessage struct {
	Component string                  `json:"component"`
	Type      string                  `json:"type"`
	Severity  platformevents.Severity `json:"severity"`
	Time      time.Time               `json:"time"`
	Incident  string                  `json:"incident_id,omitempty"`
}
type alertDeliveryJob struct {
	Revision int64
	Message  alertDeliveryMessage
	Test     bool
}
type alertDelivery struct {
	mu                    sync.Mutex
	config                alertDeliveryConfig
	queue                 chan alertDeliveryJob
	available             bool
	sent, failed, dropped uint64
	last                  map[string]time.Time
	seen                  map[string]time.Time
	lastStatus            string
}

var coreAlertDelivery *alertDelivery

func newAlertDelivery(c alertDeliveryConfig, available bool) *alertDelivery {
	return &alertDelivery{config: c, available: available, queue: make(chan alertDeliveryJob, 32), last: map[string]time.Time{}, seen: map[string]time.Time{}, lastStatus: "idle"}
}
func deliveryMessage(e platformevents.Event) (alertDeliveryMessage, bool) {
	if (e.Component == "tls" || strings.HasPrefix(e.Type, "network-doctor.")) && e.Context["notify"] != true {
		return alertDeliveryMessage{}, false
	}
	if !historyComponent(e.Component) || !historyType(e.Type) || !incidentHistoryID.MatchString(e.IncidentID) || e.Time.IsZero() {
		return alertDeliveryMessage{}, false
	}
	switch e.Type {
	case "network-doctor.divergence", "network-doctor.recovered", "tls.problem", "tls.changed", "tls.key-changed", "tls.recovered", "automation.notification", "alert.opened", "alert.severity_changed", "alert.resolved", "device.storage.warning", "device.storage.critical", "device.storage.recovered", "device.thermal.warning", "device.thermal.critical", "device.thermal.recovered", "module.health.down", "module.health.escalated", "module.health.recovered", "device.network.down", "device.network.missing", "device.network.recovered", "device.watchdog.failed", "device.watchdog.recovered", "dns.upstream.down", "dns.upstream.pin-mismatch", "dns.upstream.severity_changed", "dns.upstream.recovered":
	default:
		return alertDeliveryMessage{}, false
	}
	return alertDeliveryMessage{e.Component, e.Type, e.Severity, e.Time.UTC(), e.IncidentID}, true
}
func (d *alertDelivery) enqueue(e platformevents.Event) {
	if d == nil {
		return
	}
	m, ok := deliveryMessage(e)
	if !ok || !coreLegacyAlertRules.permits(alertSource(e.Component, e.Type)) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.config
	if !d.available || (!c.Telegram && !c.Webhook) || e.Recovery && !c.Recovery || !e.Recovery && c.CriticalOnly && e.Severity != platformevents.Critical {
		return
	}
	now := time.Now()
	key := m.Incident + ":" + m.Type + ":" + string(m.Severity)
	for k, at := range d.seen {
		if now.Sub(at) >= 5*time.Minute {
			delete(d.seen, k)
		}
	}
	if _, ok := d.seen[key]; ok {
		return
	}
	if len(d.seen) >= 256 {
		d.dropped++
		return
	}
	select {
	case d.queue <- alertDeliveryJob{c.Revision, m, false}:
		d.seen[key] = now
	default:
		d.dropped++
	}
}
func (d *alertDelivery) view() map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.config
	return map[string]any{"available": d.available, "revision": c.Revision, "telegram": c.Telegram, "webhook": c.Webhook, "critical_only": c.CriticalOnly, "recovery": c.Recovery, "sent": d.sent, "failed": d.failed, "dropped": d.dropped, "last_status": d.lastStatus}
}
func sendAlertMessage(client *http.Client, c alertDeliveryConfig, channel string, m alertDeliveryMessage) bool {
	var target string
	var data []byte
	if channel == "telegram" {
		target = "https://api.telegram.org/bot" + c.Token + "/sendMessage"
		data, _ = json.Marshal(map[string]string{"chat_id": c.Chat, "text": "RouterForge: " + m.Component + " / " + m.Type + " / " + string(m.Severity) + " / " + m.Time.Format(time.RFC3339) + " / " + m.Incident})
	} else {
		target = c.URL
		data, _ = json.Marshal(m)
	}
	req, e := http.NewRequest(http.MethodPost, target, bytes.NewReader(data))
	if e != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	if channel == "telegram" {
		var result struct {
			OK bool `json:"ok"`
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
		return e == nil && len(b) <= 65536 && json.Unmarshal(b, &result) == nil && result.OK
	}
	return true
}
func (d *alertDelivery) run() {
	client := alertDeliveryClient()
	for j := range d.queue {
		for _, channel := range []string{"telegram", "webhook"} {
			d.mu.Lock()
			c := d.config
			enabled := d.available && c.Revision == j.Revision && ((channel == "telegram" && c.Telegram) || (channel == "webhook" && c.Webhook))
			if !enabled || (!j.Test && !coreLegacyAlertRules.permits(alertSource(j.Message.Component, j.Message.Type))) {
				d.mu.Unlock()
				continue
			}
			now := time.Now()
			if now.Sub(d.last[channel]) < 30*time.Second {
				d.dropped++
				d.lastStatus = "rate-limited"
				d.mu.Unlock()
				continue
			}
			d.last[channel] = now
			d.mu.Unlock()
			ok := sendAlertMessage(client, c, channel, j.Message)
			d.mu.Lock()
			if ok {
				d.sent++
				d.lastStatus = "sent"
			} else {
				d.failed++
				d.lastStatus = "failed"
			}
			d.mu.Unlock()
		}
	}
}
func registerAlertDelivery(mux *http.ServeMux, auth *authManager) {
	c, e := loadAlertDelivery(alertDeliveryPath)
	coreAlertDelivery = newAlertDelivery(c, e == nil)
	d := coreAlertDelivery
	registerAlertDeliveryHandlers(mux, d, func(r *http.Request) bool {
		if !auth.authRequired() {
			return true
		}
		u, ok := auth.sessionUser(r)
		return ok && u == "root"
	}, func(c alertDeliveryConfig) error { return saveAlertDelivery(alertDeliveryPath, c) })
	go d.run()
}
func registerAlertDeliveryHandlers(mux *http.ServeMux, d *alertDelivery, authorize func(*http.Request) bool, save func(alertDeliveryConfig) error) {
	reject := func(w http.ResponseWriter, status int, code string) {
		writeAuthJSON(w, status, map[string]string{"error": code})
	}
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		if !authorize(r) || !sameOriginRequest(r) {
			reject(w, 403, "DELIVERY_FORBIDDEN")
			return false
		}
		mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || mt != "application/json" {
			reject(w, 415, "DELIVERY_JSON_REQUIRED")
			return false
		}
		return true
	}
	mux.HandleFunc("/api/platform/alert-delivery", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeAuthJSON(w, 200, d.view())
			return
		}
		if r.Method != http.MethodPost {
			methodNotAllowedJSON(w, http.MethodPost)
			return
		}
		if !allowed(w, r) {
			return
		}
		var c alertDeliveryConfig
		if decodeManagedAlertJSON(r.Body, &c) != nil || c.validate() != nil {
			reject(w, 400, "DELIVERY_INVALID_CONFIG")
			return
		}
		d.mu.Lock()
		if !d.available || c.Revision != d.config.Revision {
			d.mu.Unlock()
			reject(w, 409, "DELIVERY_CONFLICT")
			return
		}
		c.Revision++
		if save(c) != nil {
			d.mu.Unlock()
			reject(w, 500, "DELIVERY_SAVE_FAILED")
			return
		}
		d.config = c
		d.seen = map[string]time.Time{}
		d.mu.Unlock()
		writeAuthJSON(w, 200, d.view())
	})
	mux.HandleFunc("/api/platform/alert-delivery/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowedJSON(w, http.MethodPost)
			return
		}
		if !allowed(w, r) {
			return
		}
		var input struct {
			Revision int64 `json:"revision"`
		}
		if decodeManagedAlertJSON(r.Body, &input) != nil {
			reject(w, 400, "DELIVERY_INVALID_TEST")
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		c := d.config
		if !d.available || input.Revision != c.Revision || (!c.Telegram && !c.Webhook) {
			reject(w, 409, "DELIVERY_DISABLED_OR_CHANGED")
			return
		}
		select {
		case d.queue <- alertDeliveryJob{c.Revision, alertDeliveryMessage{Component: "core", Type: "delivery.test", Severity: platformevents.Info, Time: time.Now().UTC()}, true}:
			writeAuthJSON(w, 202, map[string]bool{"queued": true})
		default:
			reject(w, 429, "DELIVERY_QUEUE_FULL")
		}
	})
}

package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/probe"
)

type dnsTLSPreviewRequest struct {
	Transport string `json:"transport"`
	Host      string `json:"host"`
	Address   string `json:"address"`
	Port      int    `json:"port"`
}

func (r dnsTLSPreviewRequest) valid() bool {
	if !validTLSMonitorHost(r.Host) || r.Transport != "dot" && r.Transport != "doh" {
		return false
	}
	if r.Transport == "doh" {
		return r.Port == 443 && r.Address == r.Host
	}
	if r.Port != 853 {
		return false
	}
	if ip, err := netip.ParseAddr(r.Address); err == nil {
		return alertPublicIP(ip)
	}
	return validTLSMonitorHost(r.Address)
}

var dnsTLSPreviewGate struct {
	sync.Mutex
	busy bool
	next time.Time
}

func acquireDNSPreview(now time.Time) bool {
	dnsTLSPreviewGate.Lock()
	defer dnsTLSPreviewGate.Unlock()
	if dnsTLSPreviewGate.busy || now.Before(dnsTLSPreviewGate.next) {
		return false
	}
	dnsTLSPreviewGate.busy = true
	dnsTLSPreviewGate.next = now.Add(5 * time.Second)
	return true
}
func releaseDNSPreview() {
	dnsTLSPreviewGate.Lock()
	dnsTLSPreviewGate.busy = false
	dnsTLSPreviewGate.Unlock()
}

// Manual, verified observation only. The existing DNS Manager Save transaction
// owns native configuration; this handler never writes a resolver or trust file.
func registerDNSCertificatePreview(mux *http.ServeMux, auth *authManager) {
	registerDNSCertificatePreviewHandler(mux, func(r *http.Request) bool {
		if !auth.authRequired() {
			return true
		}
		u, ok := auth.sessionUser(r)
		return ok && u == "root"
	})
}
func registerDNSCertificatePreviewHandler(mux *http.ServeMux, authorize func(*http.Request) bool) {
	mux.HandleFunc("/api/platform/dns-tls-preview", func(w http.ResponseWriter, r *http.Request) {
		reject := func(code int, kind string) {
			writeAuthJSON(w, code, map[string]string{"error": kind})
		}
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			reject(405, "DNS_TLS_PREVIEW_METHOD")
			return
		}
		if authorize == nil || !authorize(r) || !sameOriginRequest(r) {
			reject(403, "DNS_TLS_PREVIEW_FORBIDDEN")
			return
		}
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			reject(415, "DNS_TLS_PREVIEW_JSON_REQUIRED")
			return
		}
		var in dnsTLSPreviewRequest
		if decodeManagedAlertJSON(r.Body, &in) != nil || !in.valid() {
			reject(400, "DNS_TLS_PREVIEW_INVALID_TARGET")
			return
		}
		if !acquireDNSPreview(time.Now()) {
			reject(429, "DNS_TLS_PREVIEW_BUSY")
			return
		}
		defer releaseDNSPreview()
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		ips := []netip.Addr{}
		if ip, e := netip.ParseAddr(in.Address); e == nil {
			ips = append(ips, ip)
		} else {
			ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip4", in.Address+".")
		}
		if err != nil || len(ips) == 0 || len(ips) > 32 {
			reject(502, "DNS_TLS_PREVIEW_DNS_UNAVAILABLE")
			return
		}
		addresses := []string{}
		for _, ip := range ips {
			if !alertPublicIP(ip) {
				reject(400, "DNS_TLS_PREVIEW_NON_PUBLIC_ADDRESS")
				return
			}
			addresses = append(addresses, ip.String())
		}
		sort.Strings(addresses)
		o := probe.TLS(ctx, net.JoinHostPort(addresses[0], strconv.Itoa(in.Port)), in.Host)
		if !o.OK || o.Certificate == nil {
			reject(502, "DNS_TLS_PREVIEW_NOT_VERIFIED")
			return
		}
		pin, err := hex.DecodeString(o.Certificate.SPKISHA256)
		if err != nil || len(pin) != 32 {
			reject(502, "DNS_TLS_PREVIEW_NO_PIN")
			return
		}
		writeAuthJSON(w, 200, map[string]any{"verified": true, "address": addresses[0], "host": in.Host, "port": in.Port, "spki": base64.StdEncoding.EncodeToString(pin), "certificate": o.Certificate, "changes_applied": false})
	})
}

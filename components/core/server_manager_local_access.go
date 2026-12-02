package main

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// A direct private literal destination and private TCP peer are trusted,
// including routed private subnets. Do not depend on an interface name or
// mask. Forwarded or rewritten external connections are not trusted by header.
func routerForgeLiteralIP(host string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	ip = ip.Unmap()
	return ip, (ip.IsPrivate() || ip.IsLoopback()) && !ip.IsUnspecified() && !ip.IsMulticast()
}

func routerForgeHTTPAuthority(host string, defaultPort int) (netip.Addr, int, bool) {
	h, p, err := net.SplitHostPort(host)
	if err != nil {
		h, p = host, strconv.Itoa(defaultPort)
		if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
			h = h[1 : len(h)-1]
		} else if strings.Contains(h, ":") {
			return netip.Addr{}, 0, false
		}
	}
	ip, ok := routerForgeLiteralIP(h)
	port, err := strconv.Atoi(p)
	return ip, port, ok && err == nil && port > 0 && port <= 65535 && strconv.Itoa(port) == p
}

func routerForgeForwarded(r *http.Request) bool {
	for name := range r.Header {
		k := strings.ToLower(name)
		if k == "forwarded" || strings.HasPrefix(k, "x-forwarded-") || strings.HasPrefix(k, "x-original-") || k == "x-real-ip" || k == "x-rewrite-url" || k == "cf-connecting-ip" || k == "true-client-ip" || k == "via" {
			return true
		}
	}
	return false
}

func routerForgeTrustedLANOn(r *http.Request) bool {
	if routerForgeForwarded(r) {
		return false
	}
	defaultPort := 80
	if r.TLS != nil {
		defaultPort = 443
	}
	host, port, ok := routerForgeHTTPAuthority(r.Host, defaultPort)
	if !ok {
		return false
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || local == nil || local.Zone != "" || local.Port != port {
		return false
	}
	localIP, ok := netip.AddrFromSlice(local.IP)
	if !ok || localIP.Unmap() != host {
		return false
	}
	peerHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	peer, ok := routerForgeLiteralIP(peerHost)
	if !ok || peer.Is4() != host.Is4() {
		return false
	}
	// Loopback retains only the existing health exception in auth middleware.
	// Do not accept a local reverse proxy or self-connection as a LAN peer.
	return host.IsPrivate() && peer.IsPrivate() && peer != host
}

type routerForgeLANContextKey struct{}

func withRouterForgeLAN(r *http.Request, allowed bool) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), routerForgeLANContextKey{}, allowed))
}

func routerForgeTrustedLAN(r *http.Request) bool {
	if allowed, ok := r.Context().Value(routerForgeLANContextKey{}).(bool); ok {
		return allowed
	}
	return routerForgeTrustedLANOn(r)
}

func serverManagerLocalHTTPOn(r *http.Request) bool {
	return r.TLS == nil && routerForgeTrustedLANOn(r)
}

func serverManagerLocalHTTP(r *http.Request) bool {
	return r.TLS == nil && routerForgeTrustedLAN(r)
}

func serverManagerRootSession(auth *authManager, r *http.Request) bool {
	user, ok := auth.sessionUser(r)
	return ok && user == "root"
}

func serverManagerAccessAllowed(auth *authManager, r *http.Request) bool {
	return !auth.requiredFor(r) || serverManagerRootSession(auth, r)
}

func routerForgeExactOrigin(r *http.Request) (*url.URL, bool) {
	if len(r.Header.Values("Origin")) != 1 {
		return nil, false
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Host == "" || !strings.EqualFold(origin.Host, r.Host) || origin.User != nil || origin.Path != "" || origin.RawPath != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || origin.RawFragment != "" || origin.Opaque != "" {
		return nil, false
	}
	return origin, true
}

func routerForgeLANOrigin(r *http.Request) bool {
	if site := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if len(r.Header.Values("Origin")) == 0 {
		return true // native local clients; browser cross-origin writes carry Origin
	}
	origin, ok := routerForgeExactOrigin(r)
	return ok && ((origin.Scheme == "http" && r.TLS == nil) || (origin.Scheme == "https" && r.TLS != nil))
}

func serverManagerProtectedOrigin(r *http.Request, local func(*http.Request) bool) bool {
	origin, ok := routerForgeExactOrigin(r)
	if !ok {
		return false
	}
	// Keep the established HTTPS reverse-proxy contract for external access.
	return origin.Scheme == "https" || (origin.Scheme == "http" && local(r))
}

func serverManagerAccessRead(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/modules/server-manager/local-access" && r.URL.RawQuery == "" && !r.URL.ForceQuery
}

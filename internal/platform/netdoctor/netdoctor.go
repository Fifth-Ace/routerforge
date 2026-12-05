package netdoctor

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	platformprobe "github.com/Fifth-Ace/routerforge/internal/platform/probe"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

var doctorHostRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

type Spec struct {
	Spec  string `json:"spec"`
	Group string `json:"group"`
}
type Request struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Path     string `json:"path"`
	Spec     string `json:"spec"`
	Group    string `json:"group"`
}
type Result struct {
	TargetID   string    `json:"targetId"`
	Protocol   string    `json:"protocol"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	LatencyMs  *int64    `json:"latencyMs,omitempty"`
	Status     string    `json:"status"`
	ErrorCode  string    `json:"errorCode"`
	HTTPStatus int       `json:"httpStatus,omitempty"`
	DNSAnswers []string  `json:"dnsAnswers,omitempty"`
}

func Label(s string, max int) bool {
	if strings.TrimSpace(s) != s || s == "" || len(s) > max {
		return false
	}
	for _, c := range s {
		if c < 32 || c == 127 {
			return false
		}
	}
	return true
}
func Normalize(s Spec) (Request, error) {
	var t Request
	if !Label(s.Group, 80) || len(s.Spec) > 1400 || strings.TrimSpace(s.Spec) != s.Spec {
		return t, errors.New("INVALID_TARGET")
	}
	u, e := url.Parse(s.Spec)
	if e != nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(s.Spec, "#") {
		return t, errors.New("INVALID_TARGET_URL")
	}
	host := strings.ToLower(u.Hostname())
	if len(host) > 253 || host == "" {
		return t, errors.New("INVALID_HOST")
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		if ip.Zone() != "" || !AllowedAddress(ip) {
			return t, errors.New("ADDRESS_BLOCKED")
		}
		host = ip.Unmap().String()
		if u.Scheme == "dns" {
			return t, errors.New("DNS_REQUIRES_HOSTNAME")
		}
	} else {
		for _, label := range strings.Split(host, ".") {
			if !doctorHostRE.MatchString(label) {
				return t, errors.New("INVALID_HOST")
			}
		}
	}
	path := u.EscapedPath()
	port := 0
	switch u.Scheme {
	case "dns", "icmp":
		if u.Port() != "" || (path != "" && path != "/") {
			return t, errors.New("INVALID_TARGET_URL")
		}
	case "tcp", "tls", "http", "https":
		if u.Port() != "" {
			port, e = strconv.Atoi(u.Port())
			if e != nil || port < 1 || port > 65535 {
				return t, errors.New("INVALID_PORT")
			}
		} else {
			switch u.Scheme {
			case "tcp":
				return t, errors.New("TCP_PORT_REQUIRED")
			case "http":
				port = 80
			default:
				port = 443
			}
		}
		if u.Scheme == "tcp" || u.Scheme == "tls" {
			if path != "" && path != "/" {
				return t, errors.New("INVALID_TARGET_PATH")
			}
		}
	default:
		return t, errors.New("UNSUPPORTED_PROTOCOL")
	}
	if path == "" {
		path = "/"
	}
	if len(path) > 1024 || !strings.HasPrefix(path, "/") {
		return t, errors.New("INVALID_TARGET_PATH")
	}
	for _, c := range path {
		if c < 33 || c > 126 {
			return t, errors.New("INVALID_TARGET_PATH")
		}
	}
	authority := host
	if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}
	if port != 0 {
		authority = net.JoinHostPort(host, strconv.Itoa(port))
	}
	canonical := u.Scheme + "://" + authority
	if u.Scheme == "http" || u.Scheme == "https" {
		canonical += path
	}
	sum := sha256.Sum256([]byte(canonical))
	return Request{ID: hex.EncodeToString(sum[:12]), Protocol: u.Scheme, Host: host, Port: port, Path: path, Spec: canonical, Group: s.Group}, nil
}
func Probe(parent context.Context, t Request) (out Result) {
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	started := time.Now()
	out = Result{TargetID: t.ID, Protocol: t.Protocol, StartedAt: started.UTC(), Status: "down", ErrorCode: "NETWORK_FAILED"}
	defer func() { v := time.Since(started).Milliseconds(); out.LatencyMs = &v; out.FinishedAt = time.Now().UTC() }()
	if t.Protocol == "dns" {
		r := platformprobe.Resolve(ctx, t.Host, 5*time.Second)
		if r.OK {
			out.Status = "up"
			out.ErrorCode = ""
			out.DNSAnswers = r.Addresses
		} else {
			out.ErrorCode = "DNS_FAILED"
			if r.ErrorClass == "timeout" {
				out.ErrorCode = "TIMEOUT"
			}
		}
		return
	}
	ip, e := Resolve(ctx, t.Host)
	if e != nil {
		out.ErrorCode = "DNS_FAILED"
		if e.Error() == "address blocked" {
			out.Status = "unsupported"
			out.ErrorCode = "ADDRESS_BLOCKED"
		}
		if ctx.Err() != nil {
			out.ErrorCode = "TIMEOUT"
		}
		return
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(t.Port))
	switch t.Protocol {
	case "tcp":
		r := platformprobe.TCP(ctx, addr, 5*time.Second)
		if r.OK {
			out.Status = "up"
			out.ErrorCode = ""
		} else if r.ErrorClass == "refused" {
			out.ErrorCode = "TCP_REFUSED"
		} else if r.ErrorClass == "timeout" {
			out.ErrorCode = "TIMEOUT"
		} else {
			out.ErrorCode = "TCP_FAILED"
		}
	case "tls":
		r := platformprobe.TLS(ctx, addr, t.Host)
		if r.OK {
			out.Status = "up"
			out.ErrorCode = ""
		} else if r.TrustError != "" {
			out.ErrorCode = "TLS_CERTIFICATE"
		} else if strings.Contains(r.ErrorClass, "timeout") {
			out.ErrorCode = "TIMEOUT"
		} else if r.ErrorClass == "busy" {
			out.Status = "unsupported"
			out.ErrorCode = "PROBE_BUSY"
		} else {
			out.ErrorCode = "TLS_FAILED"
		}
	case "http", "https", "icmp":
		s := ProbeAtPath(ctx, t.Protocol, t.Host, t.Port, t.Path, 5000, func(context.Context, string) (netip.Addr, error) { return ip, nil })
		out.Status = s.Status
		out.HTTPStatus = s.HTTPStatus
		out.ErrorCode = s.Error
		if s.HTTPStatus > 0 {
			if s.HTTPStatus >= 200 && s.HTTPStatus < 400 {
				out.Status = "up"
				out.ErrorCode = ""
			} else {
				out.Status = "http-error"
				out.ErrorCode = "HTTP_STATUS"
			}
		}
	}
	return
}

// AllowedAddress and Resolve are shared with Server Manager; no new address policy.
func AllowedAddress(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !a.IsLinkLocalMulticast() && !a.IsMulticast() && !netip.MustParsePrefix("100.100.100.200/32").Contains(a) && !netip.MustParsePrefix("fd00:ec2::254/128").Contains(a) && !netip.MustParsePrefix("168.63.129.16/32").Contains(a) && !netip.MustParsePrefix("192.0.0.0/24").Contains(a)
}
func Resolve(ctx context.Context, host string) (netip.Addr, error) {
	if a, e := netip.ParseAddr(host); e == nil {
		if AllowedAddress(a) {
			return a.Unmap(), nil
		}
		return netip.Addr{}, fmt.Errorf("address blocked")
	}
	addrs, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return netip.Addr{}, e
	}
	if len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("no addresses")
	}
	for _, a := range addrs {
		if !AllowedAddress(a) {
			return netip.Addr{}, fmt.Errorf("address blocked")
		}
	}
	return addrs[0].Unmap(), nil
}

type Sample struct {
	At         time.Time
	Status     string
	LatencyMs  int64
	HTTPStatus int
	Error      string
}

// ProbeAtPath is the existing Server Manager pinned-address, no-redirect HEAD/ICMP transport.
// The resolver is supplied by the existing caller. Doctor uses its already vetted address.
func ProbeAtPath(ctx context.Context, protocol, host string, port int, path string, limit int, resolver func(context.Context, string) (netip.Addr, error)) (out Sample) {
	start := time.Now()
	out = Sample{At: start.UTC(), Status: "down"}
	defer func() { out.LatencyMs = time.Since(start).Milliseconds() }()
	if limit > 5000 {
		limit = 5000
	}
	if limit < 100 {
		limit = 100
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(limit)*time.Millisecond)
	defer cancel()
	ip, e := resolver(ctx, host)
	if e != nil {
		out.Error = "RESOLVE_OR_ADDRESS_BLOCKED"
		return out
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
	switch protocol {
	case "icmp":
		name := "ping"
		if ip.Is6() {
			name = "ping6"
		}
		binary, e := exec.LookPath(name)
		if e != nil {
			out.Status = "unsupported"
			out.Error = "PING_UNAVAILABLE"
			return out
		}
		cmd, e := safety.CommandContext(ctx, binary, "-c", "1", "-W", "2", ip.String())
		if e == nil {
			e = cmd.Run()
		}
		if e != nil {
			out.Error = "ICMP_FAILED"
		} else {
			out.Status = "up"
		}
	case "tcp":
		c, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if e != nil {
			out.Error = "TCP_FAILED"
		} else {
			c.Close()
			out.Status = "up"
		}
	case "http", "https":
		tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(c, "tcp", addr)
		}}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, e := http.NewRequestWithContext(ctx, http.MethodHead, protocol+"://"+net.JoinHostPort(host, strconv.Itoa(port))+path, nil)
		if e != nil {
			out.Error = "HTTP_REQUEST_FAILED"
			return out
		}
		resp, e := client.Do(req)
		if e != nil {
			out.Error = "HTTP_OR_TLS_FAILED"
		} else {
			resp.Body.Close()
			out.HTTPStatus = resp.StatusCode
			out.Status = "up"
			if resp.StatusCode >= 400 {
				out.Status = "http-error"
			}
		}
	}
	return out
}

// Package dnstrust provides an extra leaf-SPKI check after ordinary TLS
// verification, and a bounded, redirect-free HTTPS DNS transport.
package dnstrust

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrPinMismatch = errors.New("DNS_TLS_PIN_MISMATCH")
var ErrUnverified = errors.New("DNS_TLS_PIN_UNVERIFIED")

type Pin [sha256.Size]byte

func Parse(s string) (Pin, error) {
	var p Pin
	if len(s) != hex.EncodedLen(len(p)) || s != strings.ToLower(s) {
		return p, errors.New("invalid SPKI SHA256")
	}
	_, err := hex.Decode(p[:], []byte(s))
	if err != nil {
		return p, errors.New("invalid SPKI SHA256")
	}
	return p, nil
}

func FromCertificate(c *x509.Certificate) Pin { return sha256.Sum256(c.RawSubjectPublicKeyInfo) }
func (p Pin) String() string                  { return hex.EncodeToString(p[:]) }

// VerifyConnection is an additional check, not a trust store or replacement
// for the normal verifier. Go calls it on both full and resumed handshakes.
func (p Pin) VerifyConnection(state tls.ConnectionState) error {
	if len(state.PeerCertificates) == 0 || state.PeerCertificates[0] == nil || len(state.VerifiedChains) == 0 || len(state.VerifiedChains[0]) == 0 || state.VerifiedChains[0][0] == nil {
		return ErrUnverified
	}
	leaf := state.PeerCertificates[0]
	if !bytes.Equal(leaf.Raw, state.VerifiedChains[0][0].Raw) {
		return ErrUnverified
	}
	if FromCertificate(leaf) != p {
		return ErrPinMismatch
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return ErrUnverified
	}
	return nil
}

const maxDNSWire = 65535

type DoH struct {
	endpoint  string
	client    *http.Client
	transport *http.Transport
}

// NewDoH pins both the TLS identity and the dial addresses. It has no system
// bootstrap, proxy, redirects, QUIC early data, or alternate cleartext path.
// One reusable transport per upstream retains HTTP/2 connection pooling.
func NewDoH(host, port, path string, ips []string, pin Pin, roots *x509.CertPool, timeout time.Duration) (*DoH, error) {
	if host == "" || port == "" || len(ips) < 1 || len(ips) > 5 || timeout <= 0 {
		return nil, errors.New("invalid pinned DoH endpoint")
	}
	if path == "" {
		path = "/dns-query"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "..") {
		return nil, errors.New("invalid pinned DoH path")
	}
	addresses := make([]string, 0, len(ips))
	for _, s := range ips {
		ip, err := netip.ParseAddr(s)
		if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			return nil, errors.New("invalid pinned DoH dial address")
		}
		addresses = append(addresses, net.JoinHostPort(ip.String(), port))
	}
	want := net.JoinHostPort(host, port)
	endpoint := (&url.URL{Scheme: "https", Host: want, Path: path}).String()
	t := &http.Transport{
		Proxy:                  nil,
		ForceAttemptHTTP2:      true,
		DisableCompression:     true,
		MaxIdleConns:           2,
		MaxIdleConnsPerHost:    2,
		MaxConnsPerHost:        8,
		IdleConnTimeout:        30 * time.Second,
		TLSHandshakeTimeout:    timeout,
		ResponseHeaderTimeout:  timeout,
		MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig: &tls.Config{
			ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12,
			VerifyConnection: pin.VerifyConnection,
		},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || !strings.EqualFold(address, want) {
				return nil, errors.New("pinned DoH dial target rejected")
			}
			var last error
			for i, addr := range addresses {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				budget := timeout / time.Duration(len(addresses)-i)
				if end, ok := ctx.Deadline(); ok {
					left := time.Until(end) / time.Duration(len(addresses)-i)
					if left < budget {
						budget = left
					}
				}
				if budget <= 0 {
					return nil, context.DeadlineExceeded
				}
				c, err := (&net.Dialer{Timeout: budget}).DialContext(ctx, "tcp", addr)
				if err == nil {
					return c, nil
				}
				last = err
			}
			return nil, last
		},
	}
	return &DoH{endpoint: endpoint, transport: t, client: &http.Client{
		Transport: t, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("pinned DoH redirect prohibited") },
	}}, nil
}

func (d *DoH) Address() string { return d.endpoint }
func (d *DoH) Close() error {
	d.transport.CloseIdleConnections()
	return nil
}

func (d *DoH) Exchange(ctx context.Context, wire []byte) ([]byte, error) {
	if len(wire) < 12 || len(wire) > maxDNSWire {
		return nil, errors.New("invalid DNS wire size")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(wire))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("Content-Type", "application/dns-message")
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH unexpected HTTP status %d", resp.StatusCode)
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/dns-message" {
		return nil, errors.New("DoH unexpected Content-Type")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDNSWire+1))
	if err != nil {
		return nil, err
	}
	if len(raw) < 12 || len(raw) > maxDNSWire {
		return nil, errors.New("invalid DNS response size")
	}
	return raw, nil
}

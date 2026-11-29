package dnstrust

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func certificate(t *testing.T, key *ecdsa.PrivateKey, serial int64) *x509.Certificate {
	t.Helper()
	c := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "dns.example.com"}, DNSNames: []string{"dns.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}
func TestPinRenewalAndMismatch(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a, b := certificate(t, key, 1), certificate(t, key, 2)
	pin := FromCertificate(a)
	if bytes.Equal(a.Raw, b.Raw) || pin != FromCertificate(b) {
		t.Fatal("renewal fixture")
	}
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{b}, VerifiedChains: [][]*x509.Certificate{{b}}, DidResume: true}
	if err := pin.VerifyConnection(state); err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(FromCertificate(certificate(t, other, 3)).VerifyConnection(state), ErrPinMismatch) {
		t.Fatal("wrong key accepted")
	}
	state.VerifiedChains = nil
	if !errors.Is(pin.VerifyConnection(state), ErrUnverified) {
		t.Fatal("pin accepted without verified chain")
	}
	for _, value := range []string{"", "xyz", pin.String() + "a"} {
		if _, err := Parse(value); err == nil {
			t.Fatal("invalid pin accepted")
		}
	}
	if parsed, err := Parse(pin.String()); err != nil || parsed != pin {
		t.Fatal("pin roundtrip")
	}
}

func TestDoHVerifiedAndMismatch(t *testing.T) {
	var calls atomic.Int32
	wire := make([]byte, 12)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/dns-query" || r.Header.Get("Content-Type") != "application/dns-message" {
			t.Error("unexpected request")
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wire)
	}))
	defer s.Close()
	ip, port, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	pin := FromCertificate(s.Certificate())
	for _, tt := range []struct {
		name   string
		host   string
		pin    Pin
		ca     *x509.CertPool
		ok     bool
		badPin bool
	}{
		{"valid", "example.com", pin, roots, true, false},
		{"wrong-pin", "example.com", Pin{}, roots, false, true},
		{"wrong-host", "other.example", pin, roots, false, false},
		{"untrusted", "example.com", pin, x509.NewCertPool(), false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, err := NewDoH(tt.host, port, "/dns-query", []string{ip}, tt.pin, tt.ca, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			old := calls.Load()
			out, err := d.Exchange(context.Background(), wire)
			if tt.ok {
				if err != nil || !bytes.Equal(out, wire) || calls.Load() != old+1 {
					t.Fatalf("valid exchange %v", err)
				}
			} else if err == nil || calls.Load() != old || tt.badPin && !errors.Is(err, ErrPinMismatch) {
				t.Fatalf("invalid TLS admitted: %v", err)
			}
		})
	}
}

func TestDoHRedirectProhibited(t *testing.T) {
	var leaks atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaks.Add(1) }))
	defer plain.Close()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	ip, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	d, err := NewDoH("example.com", port, "", []string{ip}, FromCertificate(s.Certificate()), roots, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exchange(context.Background(), make([]byte, 12)); err == nil || leaks.Load() != 0 {
		t.Fatal("redirect admitted")
	}
}

func TestDoHResponseBounds(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(make([]byte, 65536))
	}))
	defer s.Close()
	ip, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	d, err := NewDoH("example.com", port, "", []string{ip}, FromCertificate(s.Certificate()), roots, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err = d.Exchange(context.Background(), make([]byte, 12)); err == nil {
		t.Fatal("oversize response admitted")
	}
}

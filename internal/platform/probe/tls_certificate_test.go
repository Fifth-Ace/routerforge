package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTLSCertificateMetadataAndTrust(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected HTTP") }))
	defer s.Close()
	addr := s.Listener.Addr().String()
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	good := tlsObserve(context.Background(), addr, &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12})
	if !good.OK || good.Certificate == nil || len(good.Certificate.FingerprintSHA256) != 64 || len(good.Certificate.SPKISHA256) != 64 || good.Certificate.NotAfter.IsZero() || good.TrustError != "" {
		t.Fatal(good)
	}
	bad := tlsObserve(context.Background(), addr, &tls.Config{RootCAs: pool, ServerName: "wrong.example", MinVersion: tls.VersionTLS12})
	if bad.OK || bad.ErrorClass != "tls-certificate" || bad.TrustError != "hostname" || bad.Certificate == nil || bad.Certificate.FingerprintSHA256 != good.Certificate.FingerprintSHA256 {
		t.Fatal(bad)
	}
	unknown := tlsObserve(context.Background(), addr, &tls.Config{RootCAs: x509.NewCertPool(), ServerName: "example.com", MinVersion: tls.VersionTLS12})
	if unknown.OK || unknown.TrustError != "unknown-authority" || unknown.Certificate == nil {
		t.Fatal(unknown)
	}
}

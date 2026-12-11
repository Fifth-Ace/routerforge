package lite

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Fifth-Ace/routerforge/internal/platform/dnstrust"
	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
)

// Exercise the exact production factory and DNS-message adapter, not merely a
// TLS callback in isolation. The loopback server is test-only; config admission
// still rejects loopback endpoints.
func TestF14PinnedDoHFactoryExchange(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(io.LimitReader(r.Body, 65536))
		if err != nil {
			t.Error(err)
			return
		}
		q := new(dns.Msg)
		if err = q.Unpack(wire); err != nil || q.Id != 0 {
			t.Error("invalid DNS wire", err)
			return
		}
		a := new(dns.Msg)
		a.SetReply(q)
		raw, err := a.Pack()
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(raw)
	}))
	defer s.Close()
	leaf := s.Certificate()
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	u := dr.Upstream{ID: "f14-test", Transport: "doh", Address: s.Listener.Addr().String(), ServerName: "example.com", Path: "/dns-query", CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})), SPKIPin: dnstrust.FromCertificate(leaf).String()}
	up, err := transportFactory(roots)(u)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	q := new(dns.Msg)
	q.SetQuestion("example.org.", dns.TypeA)
	q.Id = 412
	a, err := up.Exchange(context.Background(), q)
	if err != nil || a == nil || a.Id != 412 || q.Id != 412 || !a.Response {
		t.Fatalf("factory exchange %v", err)
	}
	u.SPKIPin = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if bad, err := transportFactory(roots)(u); err == nil {
		_ = bad.Close()
		t.Fatal("mismatched saved pin admitted")
	}
}

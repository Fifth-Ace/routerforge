package dnsrouter

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/dnstrust"
)

func f14PinnedUpstream(t *testing.T, id string) Upstream {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "dns.example.com"}, DNSNames: []string{"dns.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return Upstream{ID: id, Transport: "dot", Address: "9.9.9.9:853", ServerName: "dns.example.com", CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), SPKIPin: dnstrust.FromCertificate(cert).String()}
}
func TestF14ExplicitPinAndConfigValidation(t *testing.T) {
	u := f14PinnedUpstream(t, "one")
	if verify, err := UpstreamPinVerifier(u); err != nil || verify == nil {
		t.Fatalf("valid pin: %v", err)
	}
	for _, change := range []func(*Upstream){
		func(v *Upstream) { v.CertificatePEM = "" }, func(v *Upstream) { v.SPKIPin = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" }, func(v *Upstream) { v.Transport = "udp" }, func(v *Upstream) { v.ServerName = "other.example.com" }, func(v *Upstream) { v.Transport = "doh"; v.HTTP3Mode = "auto" },
	} {
		v := u
		change(&v)
		if _, err := UpstreamPinVerifier(v); err == nil {
			t.Fatal("invalid pin accepted")
		}
	}
	u.SPKIPin = ""
	if v, err := UpstreamPinVerifier(u); err != nil || v != nil {
		t.Fatal("old public snapshot auto-enabled pin")
	}
}
func TestF14PinnedFallbackAndGroup(t *testing.T) {
	a := f14PinnedUpstream(t, "one")
	b := a
	b.ID = "two"
	b.Address = "1.1.1.1:853"
	a.Fallbacks = []string{"two"}
	c := Config{SchemaVersion: SchemaVersion, Upstreams: []Upstream{a, b}, Rules: []Rule{}}
	if _, err := Compile(c); err != nil {
		t.Fatal(err)
	}
	c.Upstreams[1].SPKIPin = ""
	if _, err := Compile(c); err == nil {
		t.Fatal("unprotected fallback accepted")
	}
	c.Upstreams[0].Fallbacks = nil
	c.Groups = []DNSGroup{{ID: "group", Name: "Pinned", Servers: []string{"one", "two"}, EncryptedOnly: true}}
	if _, err := Compile(c); err == nil {
		t.Fatal("mixed DNS group accepted")
	}
	c.Upstreams[1] = b
	if _, err := Compile(c); err != nil {
		t.Fatal(err)
	}
}

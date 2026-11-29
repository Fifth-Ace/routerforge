package dnsrouter

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"

	"github.com/Fifth-Ace/routerforge/internal/platform/dnstrust"
)

// A saved PEM is never installed into RootCAs. The explicit pin is an extra
// constraint on the verified peer. Old configs without a pin keep CA-only TLS.
func UpstreamPinVerifier(u Upstream) (func(tls.ConnectionState) error, error) {
	if u.SPKIPin == "" {
		return nil, nil
	}
	if u.Transport != "dot" && u.Transport != "doh" {
		return nil, errors.New("SPKI pin requires DoT or DoH")
	}
	if u.HTTP3Mode != "" && u.HTTP3Mode != "off" {
		return nil, errors.New("SPKI pin requires DoH HTTP/1.1 or HTTP/2 (disable HTTP/3)")
	}
	if u.CertificatePEM == "" {
		return nil, errors.New("SPKI pin requires a saved public certificate")
	}
	if err := validateSavedCertificateP90(u.Transport, u.ServerName, u.CertificatePEM); err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(u.CertificatePEM))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	pin, err := dnstrust.Parse(u.SPKIPin)
	if err != nil || pin != dnstrust.FromCertificate(cert) {
		return nil, errors.New("SPKI pin does not match saved certificate")
	}
	return pin.VerifyConnection, nil
}

func samePinPolicy(a, b Upstream) bool { return (a.SPKIPin == "") == (b.SPKIPin == "") }

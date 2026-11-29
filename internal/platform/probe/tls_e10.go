package probe

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"time"
)

type CertificateMetadata struct {
	Subject           string    `json:"subject"`
	SPKISHA256        string    `json:"spki_sha256"`
	Issuer            string    `json:"issuer"`
	NotBefore         time.Time `json:"not_before"`
	NotAfter          time.Time `json:"not_after"`
	FingerprintSHA256 string    `json:"fingerprint_sha256"`
}

type TLSObservation struct {
	OK          bool
	TCPMS       *int64
	HandshakeMS *int64
	ErrorClass  string
	Certificate *CertificateMetadata
	TrustError  string
}

// Only the explicitly requested address; standard hostname/IP SAN and trust verification.
// No certificate bypass, HTTP request, redirect, credentials, or fallback port.
var tlsSlots = make(chan struct{}, 2)

func TLS(ctx context.Context, address, serverName string) TLSObservation {
	return tlsObserve(ctx, address, &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12})
}
func certificateMetadata(c *x509.Certificate) *CertificateMetadata {
	if c == nil {
		return nil
	}
	issuer := c.Issuer.String()
	if len(issuer) > 256 {
		issuer = issuer[:256]
	}
	subject := c.Subject.String()
	if len(subject) > 256 {
		subject = subject[:256]
	}
	sum := sha256.Sum256(c.Raw)
	spki := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return &CertificateMetadata{Subject: strings.ToValidUTF8(subject, ""), SPKISHA256: hex.EncodeToString(spki[:]), Issuer: strings.ToValidUTF8(issuer, ""), NotBefore: c.NotBefore.UTC(), NotAfter: c.NotAfter.UTC(), FingerprintSHA256: hex.EncodeToString(sum[:])}
}
func tlsTrustError(e error) string {
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(e, &host):
		return "hostname"
	case errors.As(e, &unknown):
		return "unknown-authority"
	case errors.As(e, &invalid):
		if invalid.Reason == x509.Expired {
			return "validity"
		}
		return "certificate-invalid"
	default:
		return "certificate"
	}
}
func tlsObserve(parent context.Context, address string, cfg *tls.Config) TLSObservation {
	select {
	case tlsSlots <- struct{}{}:
		defer func() { <-tlsSlots }()
	default:
		return TLSObservation{ErrorClass: "busy"}
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	started := time.Now()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	connectMS := time.Since(started).Milliseconds()
	out := TLSObservation{TCPMS: &connectMS}
	if err != nil {
		out.ErrorClass = "tcp-" + tlsErrorClass(err)
		return out
	}
	defer conn.Close()
	start := time.Now()
	client := tls.Client(conn, cfg)
	err = client.HandshakeContext(ctx)
	ms := time.Since(start).Milliseconds()
	out.HandshakeMS = &ms
	if err != nil {
		out.ErrorClass = "tls-" + tlsErrorClass(err)
		// The standard verifier returns public peer certificates on a verification
		// error. They remain untrusted and OK stays false; no second handshake.
		var verification *tls.CertificateVerificationError
		if errors.As(err, &verification) {
			if len(verification.UnverifiedCertificates) > 0 {
				out.Certificate = certificateMetadata(verification.UnverifiedCertificates[0])
			}
			out.TrustError = tlsTrustError(err)
		}
		return out
	}
	state := client.ConnectionState()
	if len(state.PeerCertificates) > 0 {
		out.Certificate = certificateMetadata(state.PeerCertificates[0])
	}
	out.OK = true
	return out
}
func tlsErrorClass(e error) string {
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var ne net.Error
	switch {
	case errors.As(e, &cert) || errors.As(e, &unknown) || errors.As(e, &host):
		return "certificate"
	case errors.Is(e, context.Canceled):
		return "cancelled"
	case errors.Is(e, context.DeadlineExceeded) || errors.As(e, &ne) && ne.Timeout():
		return "timeout"
	default:
		return "failed"
	}
}

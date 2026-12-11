package lite

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/dnstrust"
	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
)

type pinnedDoH struct{ *dnstrust.DoH }

func newPinnedDoH(u dr.Upstream, roots *x509.CertPool) (*pinnedDoH, error) {
	if _, err := dr.UpstreamPinVerifier(u); err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(u.Address)
	if err != nil {
		return nil, err
	}
	pin, err := dnstrust.Parse(u.SPKIPin)
	if err != nil {
		return nil, err
	}
	ips := append([]string{host}, u.BootstrapIPs...)
	d, err := dnstrust.NewDoH(u.ServerName, port, u.Path, ips, pin, roots, 3*time.Second)
	if err != nil {
		return nil, err
	}
	return &pinnedDoH{d}, nil
}

// DNS wire ID zero for DoH; restore the caller's ID without modifying req.
func (d *pinnedDoH) Exchange(ctx context.Context, req *dns.Msg) (*dns.Msg, error) {
	if req == nil || len(req.Question) != 1 {
		return nil, errors.New("invalid DoH question")
	}
	q := req.Copy()
	q.Id = 0
	wire, err := q.Pack()
	if err != nil {
		return nil, err
	}
	raw, err := d.DoH.Exchange(ctx, wire)
	if err != nil {
		return nil, err
	}
	out := new(dns.Msg)
	if err = out.Unpack(raw); err != nil {
		return nil, err
	}
	if !out.Response || out.Id != 0 || out.Opcode != q.Opcode || len(out.Question) != 1 || out.Question[0].Qclass != q.Question[0].Qclass || out.Question[0].Qtype != q.Question[0].Qtype || !strings.EqualFold(out.Question[0].Name, q.Question[0].Name) {
		return nil, errors.New("invalid DoH response identity")
	}
	out.Id = req.Id
	return out, nil
}

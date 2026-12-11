package lite

import (
	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
	"net"
	"testing"
	"time"
)

func TestF10TraceSummary(t *testing.T) {
	now := time.Now()
	rows := []Trace{{Time: now.Add(-time.Second), Name: "example.org", Client: "192.0.2.1", Used: "one", Success: false}, {Time: now, Name: "example.org", Client: "192.0.2.1", Used: "two", Success: true, FailureFallback: true}, {Time: now, Internal: true}, {Time: now.Add(time.Hour)}}
	x := f10TraceSummary(rows, "example.org", "", "192.0.2.1", "", now)
	if x.Records != 2 || x.Failed != 1 || x.FailureFallback != 1 || x.Latest == nil || x.Latest.Used != "two" || len(x.Clients) != 1 {
		t.Fatal(x)
	}
	if f10TraceSummary(rows, "example.org", "02:11:22:33:44:55", "", "", now).Latest != nil {
		t.Fatal("hypothetical identity matched")
	}
}
func TestF10ResponseEvidence(t *testing.T) {
	var e f10ResponseEvidence
	q := new(dns.Msg)
	q.SetQuestion("example.org.", dns.TypeAAAA)
	q.SetEdns0(1232, true)
	a := new(dns.Msg)
	a.SetReply(q)
	a.AuthenticatedData = true
	rr, err := dns.NewRR("example.org. 60 IN AAAA 2001:db8::1")
	if err != nil {
		t.Fatal(err)
	}
	a.Answer = []dns.RR{rr}
	e.observe(q, a, false)
	e.observe(q, nil, false)
	v := e.snapshot()
	if v.Handled != 2 || v.Replies != 1 || v.NoReply != 1 || v.ClientDO != 2 || v.ReplyAD != 1 || v.AAAAWithAnswer != 1 || v.DNS64Synthesized != 0 {
		t.Fatal(v)
	}
}

func TestF10SimulationACLAndLocal(t *testing.T) {
	c := dr.Config{Service: &dr.ServiceConfig{CacheBytes: 65536, AllowedNetworks: []string{"192.0.2.0/24"}, LocalDNS: &dr.LocalDNSConfig{Enabled: true, Records: []dr.LocalDNSRecord{{Name: "test.rf.home.arpa", Type: "A", Value: "192.168.1.1", TTL: 60}}}}}
	x := f10Simulate(c, nil, nil, dr.ClientDecision{}, "test.rf.home.arpa", "", "192.0.2.1", "A")
	if x.ACL != "allowed" || x.Local != "authoritative_local" || x.LocalAnswerCount == nil || *x.LocalAnswerCount != 1 {
		t.Fatal(x)
	}
	_, network, _ := net.ParseCIDR("192.0.2.0/24")
	e := &Engine{allowed: []*net.IPNet{network}, localRecords: compileLocalRecordsP35(c.Service.LocalDNS)}
	x = f10Simulate(c, nil, e, dr.ClientDecision{}, "test.rf.home.arpa", "", "198.51.100.1", "A")
	if x.ACL != "denied" || x.Local != "blocked_by_acl" || x.LocalAnswerCount != nil {
		t.Fatal(x)
	}
	x = f10Simulate(c, nil, nil, dr.ClientDecision{}, "test.rf.home.arpa", "", "198.51.100.1", "AAAA")
	if x.ACL != "not_in_configured_networks" || x.LocalAnswerCount == nil || *x.LocalAnswerCount != 0 {
		t.Fatal(x)
	}
}

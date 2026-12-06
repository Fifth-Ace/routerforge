package main

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestF10BenchmarkStats(t *testing.T) {
	a, b, c := 1.0, 4.0, 9.0
	r := f10BenchResult{Samples: []f10BenchSample{{Status: "NOERROR", RTTMS: &a}, {Status: "NOERROR", RTTMS: &b}, {Status: "NXDOMAIN", RTTMS: &c}, {Status: "TIMEOUT"}}}
	f10BenchSummarize(&r)
	if r.ValidReplies != 2 || *r.Min != 1 || *r.Avg != 2.5 || *r.P95 != 4 || *r.Max != 4 {
		t.Fatalf("%+v", r)
	}
	empty := f10BenchResult{}
	f10BenchSummarize(&empty)
	if empty.Avg != nil {
		t.Fatal("false sample")
	}
}
func TestF10BenchmarkValidatesQuestion(t *testing.T) {
	for _, bad := range []bool{false, true} {
		l, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer l.Close()
			_ = l.SetDeadline(time.Now().Add(2 * time.Second))
			b := make([]byte, 512)
			n, a, e := l.ReadFrom(b)
			if e != nil {
				return
			}
			binary.BigEndian.PutUint16(b[2:4], 0x8180)
			if bad {
				b[0] ^= 1
			}
			_, _ = l.WriteTo(b[:n], a)
		}()
		out := f10BenchSampleUDP(context.Background(), l.LocalAddr().String(), 28)
		<-done
		want := "NOERROR"
		if bad {
			want = "INVALID_RESPONSE"
		}
		if out.Status != want {
			t.Fatalf("%+v", out)
		}
	}
}

func TestF10BenchmarkRouteObservation(t *testing.T) {
	now := time.Now().UTC()
	m := UpstreamMeta{Port: 40516, Profile: "Policy0", Protocol: "DoT", Target: "9.9.9.9", SNI: "dns.quad9.net", PolicyMark: 0x100, PolicyTable: 12, LinuxInterface: "eth0"}
	st := &Store{lastDiscovery: now, upstreams: map[uint16]*upstreamState{40516: {meta: m}}}
	req := f10BenchRequest{Kind: "native", Port: m.Port, Profile: m.Profile, Protocol: m.Protocol, Target: m.Target, SNI: m.SNI}
	endpoint, ev, ok := st.f10NativeEndpointEvidence(req, now)
	if !ok || endpoint != "127.0.0.1:40516" || ev == nil || ev.PolicyMark != m.PolicyMark || ev.IPv4DefaultObserved {
		t.Fatalf("%q %+v %v", endpoint, ev, ok)
	}
	changed := *ev
	changed.PolicyTable++
	if f10SameObservedRoute(ev, &changed) || !f10SameObservedRoute(ev, ev) {
		t.Fatal("route drift")
	}
	req.Profile = "System"
	if _, _, ok := st.f10NativeEndpointEvidence(req, now); ok {
		t.Fatal("wrong identity accepted")
	}
	req.Profile = m.Profile
	if _, _, ok := st.f10NativeEndpointEvidence(req, now.Add(6*time.Minute)); ok {
		t.Fatal("stale discovery accepted")
	}
}

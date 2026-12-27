package dnsrouter

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestBuildProbeQuerySupportsAAndRejectsUnsafeNames(t *testing.T) {
	q, err := buildProbeQuery("Example.COM.", 1)
	if err != nil || len(q) < 20 {
		t.Fatalf("query err=%v len=%d", err, len(q))
	}
	if _, err := buildProbeQuery("bad..example", 1); err == nil {
		t.Fatal("unsafe probe name accepted")
	}
}

func TestProbeUpstreamReportsMeasuredFailure(t *testing.T) {
	f, err := NewShadowForwarder(Config{SchemaVersion: 1, Upstreams: []Upstream{{ID: "u", Transport: "udp", Address: "127.0.0.1:1"}}, Rules: []Rule{{ID: "r", Domain: "example.com", Match: "suffix", Upstream: "u"}}}, ShadowOptions{Listen: "127.0.0.1:55358", Timeout: 200 * time.Millisecond, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("offline") }})
	if err != nil {
		t.Fatal(err)
	}
	r := probeUpstream(context.Background(), f, Upstream{ID: "u", Transport: "udp", Address: "127.0.0.1:1"}, "example.com", 1)
	if r.Measured || r.Error == "" {
		t.Fatalf("probe=%+v", r)
	}
}

func TestUpstreamStatsDistinguishUnmeasuredFromZeroLatency(t *testing.T) {
	f, err := NewShadowForwarder(Config{SchemaVersion: 1, Upstreams: []Upstream{{ID: "u", Transport: "udp", Address: "127.0.0.1:1"}}, Rules: []Rule{{ID: "r", Domain: "example.com", Match: "suffix", Upstream: "u"}}}, ShadowOptions{Listen: "127.0.0.1:55359"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Stats().Upstreams["u"]; got.Measured {
		t.Fatalf("new upstream must be unmeasured: %+v", got)
	}
	f.recordUpstream("u", true, 0)
	got := f.Stats().Upstreams["u"]
	if !got.Measured || got.LastMeasuredAt == "" {
		t.Fatalf("recorded upstream must carry measurement metadata: %+v", got)
	}
}

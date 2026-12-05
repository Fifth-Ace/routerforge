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

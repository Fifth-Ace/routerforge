package netdoctor

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
)

func TestNormalizeAndBlockedAddress(t *testing.T) {
	for _, c := range []struct{ input, want string }{
		{"https://Example.org/health", "https://example.org:443/health"},
		{"dns://Example.org", "dns://example.org"},
		{"tls://example.org", "tls://example.org:443"},
		{"tcp://192.168.1.1:22", "tcp://192.168.1.1:22"},
	} {
		got, err := Normalize(Spec{c.input, "General"})
		if err != nil || got.Spec != c.want || len(got.ID) != 24 {
			t.Fatalf("%s: %+v %v", c.input, got, err)
		}
		again, err := Normalize(Spec{got.Spec, got.Group})
		if err != nil || got != again {
			t.Fatal("normalization not idempotent")
		}
	}
	for _, input := range []string{"tcp://example.org", "http://127.0.0.1/", "https://user:pass@example.org/", "http://169.254.169.254/", "https://example.org/?token=x", "dns://1.1.1.1"} {
		if _, err := Normalize(Spec{input, "General"}); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}

func TestSharedPinnedHead(t *testing.T) {
	called := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if r.Method != "HEAD" || r.URL.Path != "/health" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Location", "/must-not-follow")
		w.WriteHeader(302)
	}))
	defer s.Close()
	_, p, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	r := ProbeAtPath(context.Background(), "http", "example.org", port, "/health", 5000, func(context.Context, string) (netip.Addr, error) { return netip.MustParseAddr("127.0.0.1"), nil })
	if r.Status != "up" || r.HTTPStatus != 302 || called != 1 {
		t.Fatalf("unexpected result %+v calls %d", r, called)
	}
}

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
)

func TestF14NativePreviewTargets(t *testing.T) {
	for _, tc := range []struct {
		r  dnsTLSPreviewRequest
		ok bool
	}{
		{dnsTLSPreviewRequest{"dot", "dns.example.com", "9.9.9.9", 853}, true},
		{dnsTLSPreviewRequest{"doh", "dns.example.com", "dns.example.com", 443}, true},
		{dnsTLSPreviewRequest{"dot", "dns.example.com", "127.0.0.1", 853}, false},
		{dnsTLSPreviewRequest{"dot", "dns.example.com", "192.168.1.1", 853}, false},
		{dnsTLSPreviewRequest{"dot", "dns.example.com", "169.254.1.1", 853}, false},
		{dnsTLSPreviewRequest{"dot", "dns.example.com", "9.9.9.9", 22}, false},
		{dnsTLSPreviewRequest{"doh", "dns.example.com", "other.example.com", 443}, false},
		{dnsTLSPreviewRequest{"doh", "127.0.0.1", "127.0.0.1", 443}, false},
	} {
		if tc.r.valid() != tc.ok {
			t.Fatal(tc)
		}
	}
	mux := http.NewServeMux()
	registerDNSCertificatePreviewHandler(mux, func(*http.Request) bool { return false })
	r := httptest.NewRequest(http.MethodPost, "http://router/api/platform/dns-tls-preview", strings.NewReader(`{}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
func TestF14DNSPinMismatchIncident(t *testing.T) {
	now := time.Now().UTC()
	b, err := json.Marshal(map[string]any{"active": true, "revision": "revision", "upstreams": []map[string]any{{"id": "dns1", "status": "DOWN", "last_checked": now.Format(time.RFC3339Nano), "last_error": "wrapped: DNS_TLS_PIN_MISMATCH"}}})
	if err != nil {
		t.Fatal(err)
	}
	rows, status := parseDNSAlertRows("dns-router", b, now)
	if status != "observed" || len(rows) != 1 || rows[0].Status != "PIN_MISMATCH" {
		t.Fatal(rows, status)
	}
	s := &dnsAlertStore{rows: map[string]dnsAlertEntry{}, status: map[string]string{}}
	var events []platformevents.Event
	s.observe("dns-router", rows, status, now, func(e platformevents.Event) { events = append(events, e) })
	a, _ := s.snapshot(now)
	if len(a) != 1 || a[0].Severity != platformevents.Critical || a[0].Context["tls_pin_mismatch"] != true || len(events) != 1 || events[0].Type != "dns.upstream.pin-mismatch" {
		t.Fatal(a, events)
	}
	if _, ok := deliveryMessage(events[0]); !ok {
		t.Fatal("pin incident not admitted to delivery")
	}
}

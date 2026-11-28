package main

import (
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestWave3DeliverySecurity(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "100.64.0.1", "169.254.169.254", "192.168.1.1", "::1", "::ffff:8.8.8.8", "198.18.0.1"} {
		if alertPublicIP(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	if !alertPublicIP(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public IP")
	}
	for _, s := range []string{"http://example.com", "https://127.0.0.1", "https://u:p@example.com", "https://example.com:8443", "https://example.com/?x=1", "https://foo.local"} {
		if _, e := alertWebhookURL(s); e == nil {
			t.Fatal(s)
		}
	}
	d := newAlertDelivery(alertDeliveryConfig{Revision: 1, CriticalOnly: true}, true)
	mux := http.NewServeMux()
	registerAlertDeliveryHandlers(mux, d, func(*http.Request) bool { return true }, func(alertDeliveryConfig) error { return nil })
	req := httptest.NewRequest("POST", "http://router/api/platform/alert-delivery", strings.NewReader(`{"revision":1,"telegram":true,"token":"123456:abcdefghijklmnopqrstuv","chat":"1234","critical_only":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "abcdefghijklmnopqrstuv") || strings.Contains(rec.Body.String(), "1234") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	id, _ := platformevents.NewEventID()
	ev := platformevents.Event{Component: "dns", Type: "dns.upstream.down", Severity: platformevents.Critical, Time: time.Now(), IncidentID: id, Message: "SECRET"}
	d.enqueue(ev)
	if len(d.queue) != 1 {
		t.Fatal("queue")
	}
	j := <-d.queue
	if j.Message.Component != "dns" || j.Message.Incident != id {
		t.Fatal(j)
	}
	d.enqueue(ev)
	if len(d.queue) != 0 {
		t.Fatal("duplicate delivery queued")
	}
	ev.Severity = platformevents.Warning
	d.enqueue(ev)
	if len(d.queue) != 0 {
		t.Fatal("critical filter")
	}
}

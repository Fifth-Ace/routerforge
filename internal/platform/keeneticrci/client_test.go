package keeneticrci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(r *http.Request, code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}
}
func testStore(t *testing.T) Store { return Store{Dir: filepath.Join(t.TempDir(), "auth")} }
func TestLegacyTokenReloadAndMethods(t *testing.T) {
	s := testStore(t)
	want := ""
	calls := 0
	tr := transport{load: s.Load, base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if got := r.Header.Get(Header); got != want {
			t.Fatalf("unexpected token presence")
		}
		return response(r, 200, `{"status":"ok"}`), nil
	})}
	client := &http.Client{Transport: tr}
	for i, method := range []string{"GET", "POST", "DELETE", "GET"} {
		if i == 1 {
			want = "firstToken"
			if err := s.Save(Credential{want, "manual"}); err != nil {
				t.Fatal(err)
			}
		}
		if i == 3 {
			want = "nextToken"
			if err := s.Save(Credential{want, "automatic"}); err != nil {
				t.Fatal(err)
			}
		}
		req, _ := http.NewRequest(method, BaseURL+"/show/version", nil)
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if req.Header.Get(Header) != "" {
			t.Fatal("mutated caller request")
		}
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}
func TestEnforcedAuthNoFallback(t *testing.T) {
	for _, code := range []int{401, 403} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			calls := 0
			tr := transport{load: func() (Credential, error) { return Credential{"badToken", "manual"}, nil }, base: roundTripFunc(func(r *http.Request) (*http.Response, error) { calls++; return response(r, code, "badToken"), nil })}
			c := &http.Client{Transport: tr}
			req, _ := http.NewRequest("POST", BaseURL+"/", strings.NewReader("{}"))
			_, err := c.Do(req)
			if !errors.Is(err, ErrAuthorization) || strings.Contains(err.Error(), "badToken") || calls != 1 {
				t.Fatalf("unsafe authorization failure: calls=%d", calls)
			}
		})
	}
}
func TestNoTokenOutsideNativeOrigin(t *testing.T) {
	loads := 0
	tr := transport{load: func() (Credential, error) { loads++; return Credential{"secret", "manual"}, nil }, base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get(Header) != "" {
			t.Fatal("token leaked")
		}
		return response(r, 200, "{}"), nil
	})}
	for _, u := range []string{"http://127.0.0.1:80/rci", "https://127.0.0.1:79/rci", "http://example.test/rci", "http://127.0.0.1:79/other"} {
		req, _ := http.NewRequest("GET", u, nil)
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if loads != 0 {
		t.Fatal(loads)
	}
}
func TestRedirectNotFollowed(t *testing.T) {
	c := newHTTPClient(time.Second, func() (Credential, error) { return Credential{}, nil })
	calls := 0
	c.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		resp := response(r, 302, "")
		resp.Header.Set("Location", "http://example.test/")
		return resp, nil
	})
	r, err := c.Get(BaseURL + "/show/version")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if calls != 1 || r.StatusCode != 302 {
		t.Fatal(calls, r.StatusCode)
	}
}
func TestPrivateStoreAndMalformedCredential(t *testing.T) {
	s := testStore(t)
	if err := s.Save(Credential{"secret", "manual"}); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.Dir, credentialName)
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("file mode", err)
	}
	if err := os.WriteFile(p, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	tr := transport{load: s.Load, base: roundTripFunc(func(r *http.Request) (*http.Response, error) { calls++; return response(r, 200, "{}"), nil })}
	req, _ := http.NewRequest("GET", BaseURL+"/show/version", nil)
	_, err = tr.RoundTrip(req)
	if !errors.Is(err, ErrCredential) || calls != 0 {
		t.Fatal("silent legacy fallback", err)
	}
	if err := s.Forget(); err != nil {
		t.Fatal(err)
	}
	c, err := s.Load()
	if err != nil || c.Token != "" {
		t.Fatal("forget failed", err)
	}
}
func TestProbeRejectsErrorAndUnexpectedPayload(t *testing.T) {
	for _, body := range []string{`{"status":"error","release":"5.2.1"}`, `{"show":{"status":"error"}}`, `{}`, `<html>`} {
		c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return response(r, 200, body), nil })}
		if p := probeWithClient(context.Background(), c); p.State != "invalid_response" {
			t.Fatal(p)
		}
	}
}
func TestProvisionExplicitAndReuse(t *testing.T) {
	s := testStore(t)
	calls := []string{}
	m := Manager{Store: s, run: func(_ context.Context, cmd string) ([]byte, error) {
		calls = append(calls, cmd)
		return []byte("id: 6\nvalue: newToken\n"), nil
	}, probe: func(_ context.Context, c Credential) ProbeResult {
		if c.Token == "newToken" {
			return ProbeResult{"reachable", "5.2.1"}
		}
		return ProbeResult{State: "authorization_required"}
	}}
	a, err := m.Automatic(context.Background(), false)
	if err != nil || !a.Configured || a.Source != "automatic" {
		t.Fatal(a, err)
	}
	if len(calls) != 2 || calls[0] != "authentication token generate RouterForge" || calls[1] != "system configuration save" {
		t.Fatal(calls)
	}
	_, err = m.Automatic(context.Background(), false)
	if err != nil || len(calls) != 2 {
		t.Fatal("duplicate creation", err)
	}
	j, _ := json.Marshal(a)
	if strings.Contains(string(j), "newToken") {
		t.Fatal("status exposed token")
	}
}
func TestFailedReplacementPreservesOld(t *testing.T) {
	s := testStore(t)
	_ = s.Save(Credential{"oldToken", "manual"})
	m := Manager{Store: s, run: func(_ context.Context, cmd string) ([]byte, error) { return []byte("value: newToken"), nil }, probe: func(_ context.Context, c Credential) ProbeResult { return ProbeResult{State: "authorization_required"} }}
	if _, err := m.Manual(context.Background(), "invalidToken"); err == nil {
		t.Fatal("bad manual saved")
	}
	if _, err := m.Automatic(context.Background(), true); !errors.Is(err, ErrGenerated) {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || got.Token != "oldToken" {
		t.Fatal("old credential lost")
	}
}
func TestGeneratedParser(t *testing.T) {
	for _, body := range []string{"id: 6\nvalue: abc123", "\x1b[32mvalue:\x1b[0m\r\n  abc123\r\n"} {
		v, e := parseGenerated([]byte(body))
		if e != nil || v != "abc123" {
			t.Fatal("parse failed", e)
		}
	}
	for _, body := range []string{"value: abc\nvalue: def", "error[12]: failed\nvalue: abc", "value: abc def", "no output"} {
		if _, e := parseGenerated([]byte(body)); e == nil {
			t.Fatal("accepted malformed generation output")
		}
	}
}

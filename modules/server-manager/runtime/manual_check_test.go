package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Exercise the real protocol, not a stub that returns a successful login.
func TestW45DManualSSHAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name, password      string
		wrongKey, none      bool
		wantAuth, wantTrust string
		wantPasswordCalls   int32
	}{
		{"password", "fixture-secret", false, false, "ok", "match", 1},
		{"wrong-password", "incorrect", false, false, "failed", "match", 1},
		{"wrong-host-key", "fixture-secret", true, false, "not-checked", "changed", 0},
		{"none-auth", "fixture-secret", false, true, "not-required", "match", 0},
		{"private-key", "", false, false, "ok", "match", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer := hostTrustSigner(t)
			pinned := signer.PublicKey()
			if tc.wrongKey {
				pinned = hostTrustSigner(t).PublicKey()
			}
			var calls atomic.Int32
			cfg := &ssh.ServerConfig{NoClientAuth: tc.none, PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
				calls.Add(1)
				if string(password) != "fixture-secret" {
					return nil, errors.New("denied")
				}
				return nil, nil
			}}
			profile := &sshCredentialProfile{Username: "fixture", Method: "password", Password: tc.password}
			if tc.name == "private-key" {
				pub, priv, e := ed25519.GenerateKey(rand.Reader)
				if e != nil {
					t.Fatal(e)
				}
				sshPub, e := ssh.NewPublicKey(pub)
				if e != nil {
					t.Fatal(e)
				}
				raw, e := x509.MarshalPKCS8PrivateKey(priv)
				if e != nil {
					t.Fatal(e)
				}
				profile = &sshCredentialProfile{Username: "fixture", Method: "private-key", PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))}
				cfg.PasswordCallback = nil
				cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
					if !bytes.Equal(key.Marshal(), sshPub.Marshal()) {
						return nil, errors.New("denied")
					}
					return nil, nil
				}
			}
			cfg.AddHostKey(signer)
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c, e := l.Accept()
				if e != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(4 * time.Second))
				sc, _, _, e := ssh.NewServerConn(c, cfg)
				if e == nil {
					_ = sc.Wait()
					_ = sc.Close()
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			c, err := (&net.Dialer{}).DialContext(ctx, "tcp", l.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			in := sshCheckInput{Binding: binding{Host: "fixture", Port: 22}, Key: pinned.Marshal(), Profile: profile, Trust: "trusted", Credentials: "stored"}
			out := authenticateSSH(ctx, c, in, initialSSHResult(in))
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("fixture did not close")
			}
			if out.Authentication != tc.wantAuth || out.Trust != tc.wantTrust || out.Session != "closed" || calls.Load() != tc.wantPasswordCalls {
				t.Fatalf("auth=%s trust=%s session=%s calls=%d", out.Authentication, out.Trust, out.Session, calls.Load())
			}
		})
	}
}

func TestW45DManualTargetAndGuard(t *testing.T) {
	s := sshFixtureState(t, "vps.example", true)
	if target, ok := manualTarget(s, sshFixtureID); !ok || target.C.Protocol != "ssh" {
		t.Fatal("enabled SSH not selectable")
	}
	if _, ok := manualTarget(sshFixtureState(t, "vps.example", false), sshFixtureID); ok {
		t.Fatal("disabled SSH selected")
	}
	m := newMonitor()
	h := handler(fixed{state: s}, m)
	r := httptest.NewRequest(http.MethodPost, "/v1/manual-check", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/v1/manual-check?host=other", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
}

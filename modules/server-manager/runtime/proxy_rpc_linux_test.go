package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestW46CDProxyRPCGuard(t *testing.T) {
	good := []string{`{"op":"software-package-start","name":"nginx","token":"` + strings.Repeat("a", 64) + `","confirm":true}`, `{"op":"software-package-plan","name":"restic"}`, `{"op":"software-apt-catalog","action":"0"}`, `{"op":"software-apt-catalog","action":"1","name":"nginx"}`, `{"op":"software-apt-plan","name":"libc6:amd64"}`, `{"op":"software-package-plan","name":"nginx"}`, `{"op":"software-package-status"}`, `{"op":"software-package-reconcile","confirm":true}`, `{"op":"software-update-plan"}`, `{"op":"software-update-status"}`, `{"op":"software-update-start","token":"` + strings.Repeat("a", 64) + `","confirm":true}`, `{"op":"software-journal","name":"x-ui.service"}`, `{"op":"software-apt-plan","name":"nginx"}`, `{"op":"software-service-plan","name":"nginx.service","action":"restart"}`, `{"op":"software-service-apply","name":"nginx.service","action":"restart","token":"` + strings.Repeat("a", 64) + `","confirm":true}`, `{"op":"software-service-reconcile","name":"nginx.service","confirm":true}`, `{"op":"software-check-updates"}`, `{"op":"software-inventory"}`, `{"op":"inventory"}`, `{"op":"list"}`, `{"op":"plan","action":"upsert","name":"demo","profile":{}}`, `{"op":"apply","action":"remove","name":"demo","token":"` + strings.Repeat("a", 64) + `","confirm":true,"ackFullReload":true}`, `{"op":"recover","confirm":true,"ackFullReload":true,"ackPublicListener":true}`}
	bad := []string{`{"op":"software-package-start","name":"openssh-server","token":"` + strings.Repeat("a", 64) + `","confirm":true}`, `{"op":"software-apt-catalog","action":"-1"}`, `{"op":"software-apt-catalog","action":"0","name":";id"}`, `{"op":"software-apt-catalog","action":"0","confirm":true}`, `{"op":"software-apt-catalog","action":"10000"}`, `{"op":"software-apt-plan","name":"libc6::amd64"}`, `{"op":"software-package-plan","name":"openssh-server"}`, `{"op":"software-package-status","name":"nginx"}`, `{"op":"software-package-start","name":"nginx","token":"` + strings.Repeat("a", 64) + `"}`, `{"op":"software-package-start","name":"nginx;id","token":"` + strings.Repeat("a", 64) + `","confirm":true}`, `{"op":"software-package-reconcile","confirm":true,"name":"nginx"}`, `{"op":"software-update-plan","name":"other"}`, `{"op":"software-update-status","command":"id"}`, `{"op":"software-update-start","token":"` + strings.Repeat("a", 64) + `"}`, `{"op":"software-update-start","token":"` + strings.Repeat("a", 64) + `","confirm":true,"name":"other"}`, `{"op":"software-update-start","token":"BAD","confirm":true}`, `{"op":"software-journal","name":"x-ui.service;id"}`, `{"op":"software-apt-plan","name":"/etc/passwd"}`, `{"op":"software-service-plan","name":"ssh.service","action":"stop"}`, `{"op":"software-service-apply","name":"nginx.service","action":"restart","token":"` + strings.Repeat("a", 64) + `"}`, `{"op":"software-service-reconcile","name":"nginx.service"}`, `{"op":"software-check-updates","command":"id"}`, `{"op":"software-check-updates","confirm":true}`, `{"op":"software-inventory","confirm":true}`, `{"op":"software-inventory","command":"id"}`, `{"op":"exec","command":"id"}`, `{"op":"inventory","path":"/etc/passwd"}`, `{"op":"apply","action":"remove","name":"demo","token":"` + strings.Repeat("a", 64) + `"}`, `{"op":"plan","action":"upsert","name":"x;id","profile":{}}`, `{"op":"plan","action":"remove","name":"demo","profile":{}}`, `{"op":"list","confirm":true}`, `{"op":"recover","confirm":true,"ackFullReload":true}`}
	for _, s := range good {
		if !validProxyRPC([]byte(s)) {
			t.Fatalf("valid request denied: %s", s)
		}
	}
	for _, s := range bad {
		if validProxyRPC([]byte(s)) {
			t.Fatalf("invalid request accepted: %s", s)
		}
	}
	if validProxyRPC(bytes.Repeat([]byte("x"), proxyRPCRequestLimit+1)) {
		t.Fatal("oversize accepted")
	}
	var b proxyRPCBuffer
	if _, e := b.Write(bytes.Repeat([]byte("x"), proxyRPCResponseLimit)); e != nil {
		t.Fatal(e)
	}
	if _, e := b.Write([]byte("x")); e == nil || !b.overflow {
		t.Fatal("response cap missing")
	}
	if proxyRPCCommand != "/opt/routerforge-server/manager.sh proxy rpc" {
		t.Fatal("unexpected command")
	}
	// The runtime entrypoint must reject a forged browser request before using
	// any catalogue or vault data. The core proxy supplies the internal header.
	r := httptest.NewRequest(http.MethodGet, "/v1/proxy/ws", nil)
	w := httptest.NewRecorder()
	var m monitor
	m.remoteTerminal(nil, nil, w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized status=%d", w.Code)
	}
}

func TestW46CDProxyFixedSSHExec(t *testing.T) {
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	signer, e := ssh.NewSignerFromKey(key)
	if e != nil {
		t.Fatal(e)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if string(p) != "fixture" {
			return nil, errors.New("bad password")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		conn, e := ln.Accept()
		if e != nil {
			done <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		sc, channels, requests, e := ssh.NewServerConn(conn, cfg)
		if e != nil {
			done <- e
			return
		}
		defer sc.Close()
		go ssh.DiscardRequests(requests)
		next, ok := <-channels
		if !ok || next.ChannelType() != "session" {
			done <- errors.New("no session")
			return
		}
		ch, reqs, e := next.Accept()
		if e != nil {
			done <- e
			return
		}
		defer ch.Close()
		q, ok := <-reqs
		if !ok || q.Type != "exec" {
			done <- errors.New("not fixed exec")
			return
		}
		var cmd struct{ Command string }
		if ssh.Unmarshal(q.Payload, &cmd) != nil || cmd.Command != proxyRPCCommand {
			_ = q.Reply(false, nil)
			done <- errors.New("unexpected exec")
			return
		}
		_ = q.Reply(true, nil)
		raw, e := io.ReadAll(io.LimitReader(ch, proxyRPCRequestLimit+1))
		if e != nil || string(raw) != `{"op":"list"}` {
			done <- errors.New("invalid stdin")
			return
		}
		_, e = ch.Write([]byte(`{"schemaVersion":1,"ok":true,"data":{"profiles":[],"recoveryRequired":false}}`))
		if e != nil {
			done <- e
			return
		}
		_, e = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		_ = ch.Close()
		done <- e
	}()
	conn, e := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	sc, channels, requests, e := ssh.NewClientConn(conn, ln.Addr().String(), &ssh.ClientConfig{User: "fixture", Auth: []ssh.AuthMethod{ssh.Password("fixture")}, HostKeyCallback: ssh.FixedHostKey(signer.PublicKey())})
	if e != nil {
		t.Fatal(e)
	}
	client := ssh.NewClient(sc, channels, requests)
	defer client.Close()
	var out bytes.Buffer
	w := &terminalWriter{out: &out}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if e := serveRFSProxy(ctx, conn, client, bytes.NewReader(maskedTerminalFrame(1, []byte(`{"op":"list"}`))), w); e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(out.Bytes(), []byte(`"recoveryRequired":false`)) || !bytes.Contains(out.Bytes(), []byte(`"state":"closed"`)) {
		t.Fatalf("missing RPC response: %q", out.Bytes())
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fixture did not finish")
	}
}

func TestW49CBackupRPCGuard(t *testing.T) {
	good := []string{`{"action":"capabilities"}`, `{"action":"profiles"}`, `{"action":"tasks"}`, `{"action":"start","task":"app-1"}`, `{"action":"restore","profile":"nas","snapshot":"` + strings.Repeat("a", 64) + `"}`, `{"action":"cancel","id":"` + strings.Repeat("b", 32) + `"}`, `{"action":"task-save","spec":{"id":"app","profile":"nas","mode":"config"}}`, `{"action":"scheduler-set","enabled":true}`, `{"action":"retention-preview","task":"app"}`}
	bad := []string{`{"action":"exec","command":"id"}`, `{"action":"capabilities","action":"start","task":"app"}`, `{"action":"start","task":"../app"}`, `{"action":"restore","profile":"nas","snapshot":"latest"}`, `{"action":"task-save","spec":null}`, `{"action":"scheduler-set","enabled":"true"}`, `{"action":"retention-apply","task":"app"}`, `{"action":"check","profile":"-o"}`, `{"action":"profile-add","spec":{"id":"nas"}}`, `{"action":"task-save","spec":{"id":"app","id":"other"}}`}
	for _, raw := range good {
		if !validBackupRPC([]byte(raw), false) {
			t.Fatalf("valid request denied: %s", raw)
		}
	}
	for _, raw := range bad {
		if validBackupRPC([]byte(raw), false) {
			t.Fatalf("invalid request accepted: %s", raw)
		}
	}
	if !validBackupRPC([]byte(`{"action":"profile-add","spec":{"id":"nas"}}`), true) || validBackupRPC([]byte(`{"action":"capabilities"}`), true) {
		t.Fatal("credentials route boundary")
	}
	probe := []byte(`{"action":"sftp-probe","spec":{"host":"nas.example","port":22022}}`)
	browse := []byte(`{"action":"sftp-browse","spec":{"credentials":{"host":"nas.example","secret":"fixture"},"path":"/"}}`)
	if !validBackupRPC(probe, false) || validBackupRPC(probe, true) || !validBackupRPC(browse, true) || validBackupRPC(browse, false) {
		t.Fatal("managed SFTP credential route boundary")
	}
	keyTask := []byte(`{"action":"task-save","spec":{"id":"app","format":"rff","encrypted":true,"key":"` + strings.Repeat("a", 64) + `"}}`)
	if validBackupRPC(keyTask, false) || !validBackupRPC(keyTask, true) {
		t.Fatal("RFF task key route")
	}
	pin := []byte(`{"action":"rff-pin","storage":"nas:dsnas","id":"` + strings.Repeat("a", 32) + `"}`)
	if !validBackupRPC(pin, false) || validBackupRPC(pin, true) || validBackupRPC([]byte(`{"action":"rff-delete","storage":"nas:../x","id":"bad"}`), false) {
		t.Fatal("RFF rotation RPC boundary")
	}

	if validBackupRPC(bytes.Repeat([]byte("x"), proxyRPCRequestLimit+1), false) {
		t.Fatal("oversized request accepted")
	}
	var m monitor
	r := httptest.NewRequest(http.MethodGet, "/v1/backup/ws", nil)
	w := httptest.NewRecorder()
	m.remoteTerminal(nil, nil, w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized status=%d", w.Code)
	}
}
func TestW49CBackupFixedSSHExec(t *testing.T) {
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	signer, e := ssh.NewSignerFromKey(key)
	if e != nil {
		t.Fatal(e)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if string(p) != "fixture" {
			return nil, errors.New("bad password")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		conn, e := ln.Accept()
		if e != nil {
			done <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		sc, channels, requests, e := ssh.NewServerConn(conn, cfg)
		if e != nil {
			done <- e
			return
		}
		defer sc.Close()
		go ssh.DiscardRequests(requests)
		next, ok := <-channels
		if !ok || next.ChannelType() != "session" {
			done <- errors.New("no session")
			return
		}
		ch, reqs, e := next.Accept()
		if e != nil {
			done <- e
			return
		}
		defer ch.Close()
		q, ok := <-reqs
		if !ok || q.Type != "exec" {
			done <- errors.New("not fixed exec")
			return
		}
		var cmd struct{ Command string }
		if ssh.Unmarshal(q.Payload, &cmd) != nil || cmd.Command != backupRPCCommand {
			_ = q.Reply(false, nil)
			done <- errors.New("unexpected exec")
			return
		}
		_ = q.Reply(true, nil)
		raw, e := io.ReadAll(io.LimitReader(ch, proxyRPCRequestLimit+1))
		if e != nil || string(raw) != `{"action":"capabilities"}` {
			done <- errors.New("invalid stdin")
			return
		}
		_, e = ch.Write([]byte(`{"ok":true,"result":{"schema":1,"restic_available":true}}`))
		if e != nil {
			done <- e
			return
		}
		_, e = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		_ = ch.Close()
		done <- e
	}()
	conn, e := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	sc, channels, requests, e := ssh.NewClientConn(conn, ln.Addr().String(), &ssh.ClientConfig{User: "fixture", Auth: []ssh.AuthMethod{ssh.Password("fixture")}, HostKeyCallback: ssh.FixedHostKey(signer.PublicKey())})
	if e != nil {
		t.Fatal(e)
	}
	client := ssh.NewClient(sc, channels, requests)
	defer client.Close()
	var out bytes.Buffer
	w := &terminalWriter{out: &out}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if e := serveRFSBackup(ctx, conn, client, bytes.NewReader(maskedTerminalFrame(1, []byte(`{"action":"capabilities"}`))), w, false); e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(out.Bytes(), []byte(`"restic_available":true`)) || !bytes.Contains(out.Bytes(), []byte(`"state":"closed"`)) {
		t.Fatalf("missing RPC response: %q", out.Bytes())
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fixture did not finish")
	}
}

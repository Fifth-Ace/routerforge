package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func maskedTerminalFrame(op byte, p []byte) []byte {
	h := []byte{0x80 | op, 0x80 | byte(len(p))}
	if len(p) >= 126 {
		h = []byte{0x80 | op, 0xfe, byte(len(p) >> 8), byte(len(p))}
	}
	mask := []byte{1, 2, 3, 4}
	h = append(h, mask...)
	for i, v := range p {
		h = append(h, v^mask[i%4])
	}
	return h
}
func TestW45ETerminalFrameAndGuard(t *testing.T) {
	if terminalAccept("dGhlIHNhbXBsZSBub25jZQ==") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatal("websocket accept")
	}
	for _, p := range [][]byte{[]byte("pwd\r"), bytes.Repeat([]byte{0x1b}, 256)} {
		op, out, e := readTerminalFrame(bytes.NewReader(maskedTerminalFrame(2, p)))
		if e != nil || op != 2 || !bytes.Equal(p, out) {
			t.Fatal("masked frame")
		}
	}
	for _, raw := range [][]byte{{0x82, 1, 0}, {0x02, 0x80, 0, 0, 0, 0}, {0xc2, 0x80, 0, 0, 0, 0}, {0x83, 0x80, 0, 0, 0, 0}, {0x82, 0xfe, 0, 1}, {0x89, 0xfe, 0, 126}, {0x82, 0xff, 0, 0, 0, 0, 0, 1, 0, 1}} {
		if _, _, e := readTerminalFrame(bytes.NewReader(raw)); e == nil {
			t.Fatalf("invalid frame accepted %x", raw)
		}
	}
	base := "connectionId=" + sshFixtureID + "&etag=fixture-etag&cols=80&rows=24"
	if q, e := parseTerminalQuery(base); e != nil || q.cols != 80 || q.rows != 24 {
		t.Fatal(q, e)
	}
	for _, q := range []string{base + "&host=other", base + "&rows=25", strings.Replace(base, "cols=80", "cols=1000", 1), strings.Replace(base, "etag=fixture-etag", "etag=%ZZ", 1)} {
		if _, e := parseTerminalQuery(q); e == nil {
			t.Fatal("invalid query accepted")
		}
	}
	h := handler(fixed{state: sshFixtureState(t, "vps.example", true)}, newMonitor())
	r := httptest.NewRequest(http.MethodGet, "/v1/terminal/ws?"+base, nil)
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
	r.Header.Del("Upgrade")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	if !takeTerminal("fixture-a") || takeTerminal("fixture-a") || !takeTerminal("fixture-b") || takeTerminal("fixture-c") {
		t.Fatal("terminal limit")
	}
	releaseTerminal("fixture-a")
	releaseTerminal("fixture-b")
}

// A real local SSH server performs authentication and accepts PTY, shell and
// window-change requests. The browser protocol is driven through bounded pipes.
func TestW45ERemoteShell(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		name := "pty-and-resize"
		if wrong {
			name = "changed-host-key"
		}
		t.Run(name, func(t *testing.T) {
			signer := hostTrustSigner(t)
			pinned := signer.PublicKey()
			if wrong {
				pinned = hostTrustSigner(t).PublicKey()
			}
			var passwords atomic.Int32
			server := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
				passwords.Add(1)
				if string(p) != "fixture-secret" {
					return nil, errors.New("denied")
				}
				return nil, nil
			}}
			server.AddHostKey(signer)
			l, e := net.Listen("tcp", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			events := make(chan string, 8)
			serverDone := make(chan struct{})
			go func() {
				defer close(serverDone)
				c, e := l.Accept()
				if e != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				sc, channels, req, e := ssh.NewServerConn(c, server)
				if e != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(req)
				for next := range channels {
					if next.ChannelType() != "session" {
						_ = next.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, reqs, e := next.Accept()
					if e != nil {
						return
					}
					defer ch.Close()
					for r := range reqs {
						switch r.Type {
						case "pty-req":
							events <- "pty"
							_ = r.Reply(true, nil)
						case "shell":
							events <- "shell"
							_ = r.Reply(true, nil)
						case "window-change":
							var size struct{ Cols, Rows, Width, Height uint32 }
							if ssh.Unmarshal(r.Payload, &size) == nil && size.Cols == 100 && size.Rows == 40 {
								events <- "resize"
							}
							if r.WantReply {
								_ = r.Reply(true, nil)
							}
							command := make([]byte, 4)
							if _, e := io.ReadFull(ch, command); e != nil {
								return
							}
							if string(command) == "pwd\r" {
								events <- "input"
							}
							_, _ = ch.Write([]byte("fixture-echo\r\n"))
							var status [4]byte
							binary.BigEndian.PutUint32(status[:], 0)
							_, _ = ch.SendRequest("exit-status", false, status[:])
							_ = ch.Close()
							return
						default:
							if r.WantReply {
								_ = r.Reply(false, nil)
							}
						}
					}
					return
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c, e := (&net.Dialer{}).DialContext(ctx, "tcp", l.Addr().String())
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			inputR, inputW := io.Pipe()
			outputR, outputW := io.Pipe()
			defer inputR.Close()
			defer inputW.Close()
			defer outputR.Close()
			defer outputW.Close()
			deadline := time.AfterFunc(6*time.Second, func() { _ = inputR.Close(); _ = inputW.Close(); _ = outputR.Close(); _ = outputW.Close() })
			defer deadline.Stop()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer outputW.Close()
				runRemoteShell(ctx, c, terminalInput{SSH: sshCheckInput{Binding: binding{Host: "fixture", Port: 22}, Key: pinned.Marshal(), Profile: &sshCredentialProfile{Username: "fixture", Method: "password", Password: "fixture-secret"}}, Cols: 80, Rows: 24}, inputR, &terminalWriter{out: outputW})
			}()
			first, e := readTerminalState(outputR)
			if e != nil {
				t.Fatal(e)
			}
			if wrong {
				if first.State != "error" || first.Error != "SSH_HOST_KEY_CHANGED" || passwords.Load() != 0 {
					t.Fatal(first, passwords.Load())
				}
			} else {
				if first.State != "connected" || passwords.Load() != 1 {
					t.Fatal(first, passwords.Load())
				}
				if _, e = inputW.Write(maskedTerminalFrame(1, []byte(`{"type":"resize","cols":100,"rows":40}`))); e != nil {
					t.Fatal(e)
				}
				if _, e = inputW.Write(maskedTerminalFrame(2, []byte("pwd\r"))); e != nil {
					t.Fatal(e)
				}
				var header [2]byte
				if _, e = io.ReadFull(outputR, header[:]); e != nil || header[0] != 0x82 || header[1] != 14 {
					t.Fatal(header, e)
				}
				data := make([]byte, int(header[1]))
				if _, e = io.ReadFull(outputR, data); e != nil || string(data) != "fixture-echo\r\n" {
					t.Fatal(string(data), e)
				}
				// Drain close/status frames to permit the pipe-backed worker to finish.
				_, _ = io.Copy(io.Discard, outputR)
				for _, want := range []string{"pty", "shell", "resize", "input"} {
					select {
					case got := <-events:
						if got != want {
							t.Fatal(got, want)
						}
					case <-ctx.Done():
						t.Fatal("missing " + want)
					}
				}
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("worker not closed")
			}
			select {
			case <-serverDone:
			case <-time.After(time.Second):
				t.Fatal("SSH socket not closed")
			}
		})
	}
}

// A terminal and SFTP can coexist with one bounded RPC, but cannot take its
// reserve (nor can an RPC consume either of the two interactive slots).
func TestWorkspaceRPCReserve(t *testing.T) {
	ids := []string{"workspace-a", "workspace-a/sftp", "workspace-a/proxy", "workspace-b", "workspace-b/proxy"}
	for _, id := range ids {
		defer releaseTerminal(id)
	}
	if !takeTerminal(ids[0]) || !takeTerminal(ids[1]) || !takeTerminal(ids[2]) {
		t.Fatal("terminal + SFTP + RPC must coexist")
	}
	if takeTerminal(ids[0]) || takeTerminal(ids[3]) || takeTerminal(ids[2]) || takeTerminal(ids[4]) {
		t.Fatal("duplicate slot or pool limit bypass")
	}
	releaseTerminal(ids[2])
	if !takeTerminal(ids[4]) {
		t.Fatal("released RPC slot must be reusable")
	}
	releaseTerminal(ids[0])
	if !takeTerminal(ids[3]) {
		t.Fatal("released interactive slot must be reusable")
	}
}

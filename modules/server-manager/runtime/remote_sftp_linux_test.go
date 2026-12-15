package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestW45FSFTPRequestGuard(t *testing.T) {
	good := []sftpRequest{{ID: 1, Op: "list"}, {ID: 1, Op: "list", Path: "/"}, {ID: 1, Op: "upload", Path: "/tmp/test", Size: sftpMaxFile}, {ID: 1, Op: "edit", Path: "/tmp/test", Revision: strings.Repeat("a", 64), Size: sftpMaxEdit}, {ID: 1, Op: "chmod", Path: "/tmp/test", Mode: "640"}, {ID: 1, Op: "rename", Path: "/a", Dest: "/b"}}
	good = append(good, sftpRequest{ID: 1, Op: "copy", Path: "/a", Dest: "/b"}, sftpRequest{ID: 1, Op: "hash", Path: "/a"})
	for _, a := range good {
		if !sftpValidRequest(a) {
			t.Fatalf("valid request denied: %+v", a)
		}
	}
	bad := []sftpRequest{{Op: "list"}, {ID: 1, Op: "exec", Path: "/tmp"}, {ID: 1, Op: "remove", Path: "/"}, {ID: 1, Op: "download", Path: "relative"}, {ID: 1, Op: "download", Path: "/tmp/../etc"}, {ID: 1, Op: "rename", Path: "/a", Dest: "/"}, {ID: 1, Op: "upload", Path: "/a", Size: sftpMaxFile + 1}, {ID: 1, Op: "edit", Path: "/a", Revision: "wrong"}, {ID: 1, Op: "chmod", Path: "/a", Mode: "4755"}, {ID: 1, Op: "touch", Path: "/a\x00"}, {ID: 1, Op: "read", Path: "/a", Size: 1}, {ID: 1, Op: "list", Path: "/a", Dest: "/b"}}
	bad = append(bad, sftpRequest{ID: 1, Op: "copy", Path: "/a", Dest: "/a"}, sftpRequest{ID: 1, Op: "copy", Path: "/a", Dest: "/a/b"}, sftpRequest{ID: 1, Op: "copy", Path: "/a", Dest: "/b", Size: 1}, sftpRequest{ID: 1, Op: "hash", Path: "/a", Dest: "/b"})
	for _, a := range bad {
		if sftpValidRequest(a) {
			t.Fatalf("invalid request accepted: %+v", a)
		}
	}
	h := handler(fixed{state: sshFixtureState(t, "vps.example", true)}, newMonitor())
	r := httptest.NewRequest(http.MethodGet, "/v1/sftp/ws?connectionId="+sshFixtureID+"&etag=fixture-etag&cols=80&rows=24", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}

// Real SSH password exchange, pinned key, SFTP subsystem, and actual file IO.
// This fixture runs only in the existing Linux Server Manager test gate.
func TestW45FRemoteSFTPOperations(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		t.Run(map[bool]string{false: "authenticated-sftp", true: "changed-host-key"}[wrong], func(t *testing.T) {
			signer := hostTrustSigner(t)
			pinned := signer.PublicKey()
			if wrong {
				pinned = hostTrustSigner(t).PublicKey()
			}
			var passwords, subsystems atomic.Int32
			cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
				passwords.Add(1)
				if string(p) != "fixture-password" {
					return nil, errors.New("denied")
				}
				return nil, nil
			}}
			cfg.AddHostKey(signer)
			dir := t.TempDir()
			p := filepath.ToSlash(dir)
			initial := p + "/initial.txt"
			if e := os.WriteFile(initial, []byte("old\n"), 0640); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(initial, p+"/link.txt"); e != nil {
				t.Fatal(e)
			}
			listener, e := net.Listen("tcp", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				conn, e := listener.Accept()
				if e != nil {
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
				sc, channels, req, e := ssh.NewServerConn(conn, cfg)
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
					for request := range reqs {
						var payload struct{ Name string }
						if request.Type == "subsystem" && ssh.Unmarshal(request.Payload, &payload) == nil && payload.Name == "sftp" {
							subsystems.Add(1)
							_ = request.Reply(true, nil)
							server, e := sftp.NewServer(ch)
							if e == nil {
								_ = server.Serve()
								_ = server.Close()
							}
							return
						}
						_ = request.Reply(false, nil)
					}
					return
				}
			}()
			var input, output bytes.Buffer
			frame := func(a sftpRequest) {
				raw, e := json.Marshal(a)
				if e != nil {
					t.Fatal(e)
				}
				input.Write(maskedTerminalFrame(1, raw))
			}
			if !wrong {
				frame(sftpRequest{ID: 1, Op: "list", Path: p})
				frame(sftpRequest{ID: 2, Op: "download", Path: initial})
				frame(sftpRequest{ID: 3, Op: "mkdir", Path: p + "/folder"})
				frame(sftpRequest{ID: 4, Op: "touch", Path: p + "/folder/empty"})
				frame(sftpRequest{ID: 5, Op: "upload", Path: p + "/new.txt", Size: 7})
				input.Write(maskedTerminalFrame(2, []byte("content")))
				frame(sftpRequest{ID: 6, Op: "rename", Path: p + "/new.txt", Dest: p + "/renamed.txt"})
				frame(sftpRequest{ID: 7, Op: "chmod", Path: p + "/renamed.txt", Mode: "600"})
				frame(sftpRequest{ID: 8, Op: "upload", Path: p + "/renamed.txt", Size: 0})
				frame(sftpRequest{ID: 9, Op: "read", Path: initial})
				sum := sha256.Sum256([]byte("old\n"))
				frame(sftpRequest{ID: 10, Op: "edit", Path: initial, Size: 4, Revision: hex.EncodeToString(sum[:])})
				input.Write(maskedTerminalFrame(2, []byte("new\n")))
				frame(sftpRequest{ID: 11, Op: "edit", Path: initial, Size: 0, Revision: hex.EncodeToString(sum[:])})
				frame(sftpRequest{ID: 12, Op: "remove", Path: p + "/folder"})
				frame(sftpRequest{ID: 13, Op: "remove", Path: p + "/folder/empty"})
				frame(sftpRequest{ID: 14, Op: "remove", Path: p + "/folder"})
				frame(sftpRequest{ID: 15, Op: "copy", Path: initial, Dest: p + "/copy.txt"})
				frame(sftpRequest{ID: 16, Op: "copy", Path: initial, Dest: p + "/copy.txt"})
				frame(sftpRequest{ID: 17, Op: "hash", Path: p + "/copy.txt"})
				frame(sftpRequest{ID: 18, Op: "touch", Path: p + "/zero"})
				frame(sftpRequest{ID: 19, Op: "copy", Path: p + "/zero", Dest: p + "/zero-copy"})
				frame(sftpRequest{ID: 20, Op: "hash", Path: p + "/zero-copy"})
				frame(sftpRequest{ID: 21, Op: "copy", Path: p + "/link.txt", Dest: p + "/link-copy"})
				frame(sftpRequest{ID: 22, Op: "copy", Path: p, Dest: p + "-copy"})
				input.Write(maskedTerminalFrame(8, []byte{3, 232}))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
			if e != nil {
				t.Fatal(e)
			}
			in := sshCheckInput{Binding: binding{Host: "fixture", Port: 22}, Key: pinned.Marshal(), Profile: &sshCredentialProfile{Username: "fixture", Method: "password", Password: "fixture-password"}, Trust: "trusted", Credentials: "stored"}
			if e = runRemoteSFTP(ctx, conn, in, &input, &terminalWriter{out: &output}); e != nil {
				t.Fatal(e)
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("fixture did not close")
			}
			first, e := readTerminalState(&output)
			if e != nil {
				t.Fatal(e)
			}
			if wrong {
				if first.State != "error" || first.Error != "SSH_HOST_KEY_CHANGED" || passwords.Load() != 0 || subsystems.Load() != 0 {
					t.Fatal(first, passwords.Load(), subsystems.Load())
				}
				return
			}
			if first.State != "connected" || passwords.Load() != 1 || subsystems.Load() != 1 {
				t.Fatal(first, passwords.Load(), subsystems.Load())
			}
			// Decode the bounded server frames. No application text is treated as code.
			results := map[uint32]sftpResponse{}
			var received bytes.Buffer
			progress := false
			for output.Len() > 0 {
				h := make([]byte, 2)
				if _, e = io.ReadFull(&output, h); e != nil {
					t.Fatal(e)
				}
				n := int(h[1])
				if n == 126 {
					b := make([]byte, 2)
					if _, e = io.ReadFull(&output, b); e != nil {
						t.Fatal(e)
					}
					n = int(b[0])*256 + int(b[1])
				}
				data := make([]byte, n)
				if _, e = io.ReadFull(&output, data); e != nil {
					t.Fatal(e)
				}
				switch h[0] & 15 {
				case 2:
					received.Write(data)
				case 1:
					var msg sftpResponse
					if e = json.Unmarshal(data, &msg); e != nil {
						t.Fatal(e)
					}
					if msg.Type == "done" || msg.Type == "error" {
						results[msg.ID] = msg
					}
					if msg.ID == 5 && msg.Type == "progress" && msg.Bytes == 7 {
						progress = true
					}
				}
			}
			for _, id := range []uint32{1, 2, 3, 4, 5, 6, 7, 9, 10, 13, 14, 15, 17, 18, 19, 20} {
				if results[id].Type != "done" {
					t.Fatalf("operation %d: %+v", id, results[id])
				}
			}
			if !progress || received.String() != "old\nold\n" || results[8].Error != "SFTP_EXISTS" || results[11].Error != "SFTP_EDIT_CONFLICT" || results[12].Type != "error" {
				t.Fatal("transfer, conflict or nonrecursive remove", results, received.String())
			}
			backups, e := filepath.Glob(p + "/.routerforge-backup-*")
			if e != nil || len(backups) != 1 || results[10].Path != filepath.ToSlash(backups[0]) {
				t.Fatal("backup identity", backups, e, results[10])
			}
			saved, e := os.ReadFile(backups[0])
			if e != nil || string(saved) != "old\n" {
				t.Fatal("backup content", e)
			}
			backupInfo, e := os.Stat(backups[0])
			if e != nil || backupInfo.Mode().Perm() != 0600 {
				t.Fatal("backup permissions", e)
			}
			newSum := sha256.Sum256([]byte("new\n"))
			if results[10].Revision != hex.EncodeToString(newSum[:]) {
				t.Fatal("new revision verification")
			}
			raw, e := os.ReadFile(initial)
			if e != nil || string(raw) != "new\n" {
				t.Fatal("editor", e, string(raw))
			}
			fi, e := os.Stat(initial)
			if e != nil || fi.Mode().Perm() != 0640 {
				t.Fatal("mode preservation", e)
			}
			raw, e = os.ReadFile(p + "/renamed.txt")
			if e != nil || string(raw) != "content" {
				t.Fatal("upload/rename", e)
			}
			fi, e = os.Stat(p + "/renamed.txt")
			if e != nil || fi.Mode().Perm() != 0600 {
				t.Fatal("chmod", e)
			}
			if _, e = os.Stat(p + "/folder"); !os.IsNotExist(e) {
				t.Fatal("folder not removed", e)
			}
			copyBytes, e := os.ReadFile(p + "/copy.txt")
			if e != nil || string(copyBytes) != "new\n" {
				t.Fatal("copy bytes", e, string(copyBytes))
			}
			copyInfo, e := os.Stat(p + "/copy.txt")
			if e != nil || copyInfo.Mode().Perm() != 0640 {
				t.Fatal("copy mode", e)
			}
			zero, e := os.Stat(p + "/zero-copy")
			if e != nil || zero.Size() != 0 {
				t.Fatal("zero copy", e)
			}
			h := sha256.Sum256(copyBytes)
			z := sha256.Sum256(nil)
			if results[16].Error != "SFTP_EXISTS" || results[17].Revision != hex.EncodeToString(h[:]) || results[20].Revision != hex.EncodeToString(z[:]) || results[21].Error != "SFTP_REGULAR_FILE_REQUIRED" || results[22].Error != "SFTP_REGULAR_FILE_REQUIRED" {
				t.Fatal("copy/hash guards", results)
			}
			debris, e := filepath.Glob(p + "/.routerforge-upload-*")
			if e != nil || len(debris) != 0 {
				t.Fatal("temporary files", debris, e)
			}
		})
	}
}

func TestBackupLifecycleRPCGuard(t *testing.T) {
	cases := []struct {
		body              string
		credentials, want bool
	}{
		{`{"action":"recovery-stage-start","storage":"nas:DSNAS","id":"1234567890abcdef1234567890abcdef","key":null}`, false, true},
		{`{"action":"recovery-stage-start","storage":"nas:DSNAS","id":"1234567890abcdef1234567890abcdef","key":null}`, true, false},
		{`{"action":"recovery-stage-start","storage":"server","id":"1234567890abcdef1234567890abcdef","key":"` + strings.Repeat("a", 64) + `"}`, true, true},
		{`{"action":"recovery-stage-start","storage":"server","id":"1234567890abcdef1234567890abcdef","key":"` + strings.Repeat("a", 64) + `"}`, false, false},
		{`{"action":"recovery-stage-start","storage":"nas:../DSNAS","id":"1234567890abcdef1234567890abcdef","key":null}`, false, false},
		{`{"action":"recovery-stage-start","storage":"server","id":"1234567890abcdef1234567890abcdef"}`, false, false},
		{`{"action":"profile-update","spec":{"id":"DSNAS"}}`, true, true},
		{`{"action":"profile-update","spec":{"id":"DSNAS"}}`, false, false},
		{`{"action":"profile-label","id":"DSNAS","label":"Мой NAS"}`, false, true},
		{`{"action":"profile-enable","id":"DSNAS","enabled":false}`, false, true},
		{`{"action":"profile-check","id":"DSNAS"}`, false, true},
		{`{"action":"profile-remove","id":"DSNAS"}`, false, true},
		{`{"action":"task-enable","id":"FULL","enabled":true}`, false, true},
		{`{"action":"task-delete","id":"FULL"}`, false, true},
		{`{"action":"task-delete","id":"../FULL"}`, false, false},
		{`{"action":"task-enable","id":"FULL","enabled":"true"}`, false, false},
		{`{"action":"profile-check","id":"DSNAS","extra":true}`, false, false},
		{`{"action":"cancel","id":"FULL"}`, false, false},
		{`{"action":"run","id":"1234567890abcdef1234567890abcdef"}`, false, true},
	}
	for _, c := range cases {
		if got := validBackupRPC([]byte(c.body), c.credentials); got != c.want {
			t.Errorf("validBackupRPC(%s, %v)=%v, want %v", c.body, c.credentials, got, c.want)
		}
	}
}

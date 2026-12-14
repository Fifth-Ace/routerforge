package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" // RFC 6455 handshake, not authentication.
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/crypto/ssh"
)

const terminalLifetime = 30 * time.Minute
const terminalFrameLimit = 64 << 10

// Keep two persistent interactive workers; reserve one short-lived RPC worker.
const terminalInteractiveLimit = 2
const terminalProxyLimit = 1

var terminalSlots = struct {
	sync.Mutex
	ids map[string]bool
}{ids: map[string]bool{}}
var errTerminalFrame = errors.New("TERMINAL_FRAME_INVALID")

type terminalInput struct {
	SSH  sshCheckInput `json:"ssh"`
	Cols int           `json:"cols"`
	Rows int           `json:"rows"`
}

func terminalSize(cols, rows int) bool { return cols >= 2 && cols <= 300 && rows >= 2 && rows <= 150 }
func takeTerminal(id string) bool {
	terminalSlots.Lock()
	defer terminalSlots.Unlock()
	if terminalSlots.ids[id] {
		return false
	}
	proxy := strings.HasSuffix(id, "/proxy")
	used := 0
	for active := range terminalSlots.ids {
		if strings.HasSuffix(active, "/proxy") == proxy {
			used++
		}
	}
	limit := terminalInteractiveLimit
	if proxy {
		limit = terminalProxyLimit
	}
	if used >= limit {
		return false
	}
	terminalSlots.ids[id] = true
	return true
}
func releaseTerminal(id string) {
	terminalSlots.Lock()
	delete(terminalSlots.ids, id)
	terminalSlots.Unlock()
}
func headerToken(value, token string) bool {
	for _, x := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(x), token) {
			return true
		}
	}
	return false
}
func terminalUpgrade(r *http.Request) bool {
	key := r.Header.Values("Sec-WebSocket-Key")
	if len(key) != 1 {
		return false
	}
	raw, e := base64.StdEncoding.DecodeString(key[0])
	return e == nil && len(raw) == 16 && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && headerToken(r.Header.Get("Connection"), "upgrade") && r.Header.Get("Sec-WebSocket-Version") == "13" && r.Header.Get("Sec-WebSocket-Protocol") == ""
}
func terminalAccept(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// A bounded subset of RFC6455 used by the existing Admin binary/text terminal
// protocol. Reject fragmentation, RSV bits, invalid opcodes and unmasked data.
func readTerminalFrame(r io.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return 0, nil, e
	}
	op := h[0] & 15
	if h[0]&0xf0 != 0x80 || h[1]&0x80 == 0 {
		return 0, nil, errTerminalFrame
	}
	switch op {
	case 1, 2, 8, 9, 10:
	default:
		return 0, nil, errTerminalFrame
	}
	n := uint64(h[1] & 127)
	if n == 126 {
		var b [2]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
		if n < 126 {
			return 0, nil, errTerminalFrame
		}
	} else if n == 127 {
		var b [8]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = binary.BigEndian.Uint64(b[:])
		if n < 65536 {
			return 0, nil, errTerminalFrame
		}
	}
	if n > terminalFrameLimit || op >= 8 && n > 125 || op == 8 && n == 1 {
		return 0, nil, errTerminalFrame
	}
	var mask [4]byte
	if _, e := io.ReadFull(r, mask[:]); e != nil {
		return 0, nil, e
	}
	p := make([]byte, int(n))
	if _, e := io.ReadFull(r, p); e != nil {
		return 0, nil, e
	}
	for i := range p {
		p[i] ^= mask[i%4]
	}
	return op, p, nil
}

type terminalWriter struct {
	mu     sync.Mutex
	out    io.Writer
	closed bool
}

func (w *terminalWriter) frame(op byte, p []byte) error {
	if len(p) > 16384 {
		return errTerminalFrame
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return io.ErrClosedPipe
	}
	if op == 8 {
		w.closed = true
	}
	h := []byte{0x80 | op, byte(len(p))}
	if len(p) >= 126 {
		h = []byte{0x80 | op, 126, byte(len(p) >> 8), byte(len(p))}
	}
	if _, e := w.out.Write(h); e != nil {
		return e
	}
	if _, e := w.out.Write(p); e != nil {
		return e
	}
	return nil
}
func (w *terminalWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n := len(p)
		if n > 16384 {
			n = 16384
		}
		if e := w.frame(2, p[:n]); e != nil {
			return total, e
		}
		total += n
		p = p[n:]
	}
	return total, nil
}
func (w *terminalWriter) state(state, code string) error {
	p, _ := json.Marshal(map[string]string{"state": state, "error": code})
	return w.frame(1, p)
}

type terminalSeal struct{ trust, profile, key [32]byte }

func (m *monitor) sealTerminal(h *hostTrust, id string) (terminalSeal, error) {
	var out terminalSeal
	for i, p := range []string{h.recordPath(id), m.credentials.sshPath(id), m.credentials.dir + "/" + vaultKeyName} {
		raw, e := readPrivate(p, sshCredentialRecordLimit)
		if e != nil {
			return out, e
		}
		sum := sha256.Sum256(raw)
		clear(raw)
		switch i {
		case 0:
			out.trust = sum
		case 1:
			out.profile = sum
		case 2:
			out.key = sum
		}
	}
	return out, nil
}

type deadlineTerminalReader struct {
	r io.Reader
	c net.Conn
}

func (r deadlineTerminalReader) Read(p []byte) (int, error) {
	_ = r.c.SetReadDeadline(time.Now().Add(60 * time.Second))
	return r.r.Read(p)
}

type deadlineTerminalWriter struct{ c net.Conn }

func (w deadlineTerminalWriter) Write(p []byte) (int, error) {
	_ = w.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.c.Write(p)
}

// The daemon selects a validated catalogue target and reads an exact bound
// credential snapshot. Only the private stdin pipe receives secrets. It never
// accepts an arbitrary destination or a user-supplied password in the URL.
func (m *monitor) remoteTerminal(h *hostTrust, store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(status int, code string) { reply(w, r, status, map[string]string{"error": code}) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "SSH_ROOT_SESSION_REQUIRED")
		return
	}
	// URL.Query silently drops malformed fields; parse explicitly below.
	parsed, err := parseTerminalQuery(r.URL.RawQuery)
	download := r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/backup/download"
	if err != nil || (!download && !terminalUpgrade(r)) {
		fail(400, "TERMINAL_REQUEST_INVALID")
		return
	}
	var downloadRequest []byte
	var archiveID string
	if download {
		// Bounded form fields, no key or path from the browser.
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if r.ParseForm() != nil || len(r.PostForm) != 2 || len(r.PostForm["id"]) != 1 || len(r.PostForm["storage"]) != 1 {
			fail(400, "RFF_REQUEST_INVALID")
			return
		}
		archiveID = r.PostForm.Get("id")
		downloadRequest, _ = json.Marshal(map[string]string{"action": "portable-download", "id": archiveID, "storage": r.PostForm.Get("storage")})
		if _, _, ok := portableRequest(downloadRequest); !ok {
			fail(400, "RFF_REQUEST_INVALID")
			return
		}
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
			fail(500, "RFF_STREAM_UNAVAILABLE")
			return
		}
	}
	id := parsed.id
	slot, helper := id, "--ssh-terminal-helper"
	if r.URL.EscapedPath() == "/v1/sftp/ws" {
		slot, helper = id+"/sftp", "--sftp-helper"
	} else if r.URL.EscapedPath() == "/v1/proxy/ws" {
		slot, helper = id+"/proxy", "--proxy-helper"
	} else if r.URL.EscapedPath() == "/v1/backup/ws" {
		slot, helper = id+"/backup", "--backup-helper"
	} else if r.URL.EscapedPath() == "/v1/backup-credentials/ws" {
		slot, helper = id+"/backup", "--backup-credentials-helper"
	} else if download {
		slot, helper = id+"/backup-download", "--backup-credentials-helper"
	}
	if !takeTerminal(slot) {
		fail(429, "TERMINAL_BUSY")
		return
	}
	defer releaseTerminal(slot)
	state, err := store.Get()
	if err != nil || state.Current.ETag != parsed.etag {
		fail(409, "CATALOG_CHANGED")
		return
	}
	target, ok := manualTarget(state, id)
	if !ok || target.C.Protocol != "ssh" {
		fail(409, "SSH_CONNECTION_DISABLED")
		return
	}
	b, _, _ := sshConnectionBinding(state, id)
	if !h.mu.TryLock() {
		fail(429, "SSH_TRUST_BUSY")
		return
	}
	if !vaultMu.TryLock() {
		h.mu.Unlock()
		fail(429, "SSH_CREDENTIAL_BUSY")
		return
	}
	in, problem := sshCheckSnapshot(h, m.credentials, b)
	seal, sealErr := m.sealTerminal(h, id)
	locked := true
	unlock := func() {
		if locked {
			vaultMu.Unlock()
			h.mu.Unlock()
			locked = false
		}
	}
	defer unlock()
	if problem != "" || sealErr != nil || in.Trust != "trusted" || in.Profile == nil || in.Credentials != "stored" {
		fail(409, "SSH_TRUST_AND_PROFILE_REQUIRED")
		return
	}
	latest, err := store.Get()
	if err != nil || latest.Current.ETag != parsed.etag {
		fail(409, "CATALOG_CHANGED")
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !download && !ok {
		fail(500, "TERMINAL_UPGRADE_UNAVAILABLE")
		return
	}
	raw, err := json.Marshal(terminalInput{SSH: in, Cols: parsed.cols, Rows: parsed.rows})
	if err != nil || len(raw) > sshCredentialBodyLimit {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	defer clear(raw)
	var ctx context.Context
	var cancel context.CancelFunc
	if helper == "--backup-credentials-helper" {
		ctx, cancel = context.WithCancel(r.Context())
	} else {
		ctx, cancel = context.WithTimeout(r.Context(), terminalLifetime)
	}
	defer cancel()
	handshakeTimer := time.AfterFunc(16*time.Second, cancel)
	defer handshakeTimer.Stop()
	exe, err := os.Executable()
	if err != nil {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	cmd, err := safety.CommandContext(ctx, exe, helper)
	if err != nil {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if helper == "--sftp-helper" || helper == "--proxy-helper" || helper == "--backup-helper" || helper == "--backup-credentials-helper" {
		cmd.Env = append(os.Environ(), "GOMEMLIMIT=64MiB")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	defer stdout.Close()
	if err = cmd.Start(); err != nil {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	defer func() { cancel(); _ = stdin.Close(); _ = stdout.Close(); _ = cmd.Wait() }()
	// The first pipe record is a bounded JSON line. Subsequent bytes are masked
	// websocket frames. The helper owns SSH and frame parsing for the session.
	raw = append(raw, '\n')
	if _, err = stdin.Write(raw); err != nil {
		fail(500, "TERMINAL_WORKER_FAILED")
		return
	}
	clear(raw)
	in.Profile = nil
	// Periodically fail closed if catalogue, pinned key, profile or vault key
	// changes. All files are atomically replaced; no credential is decrypted here.
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				latest, e := store.Get()
				current, se := m.sealTerminal(h, id)
				if e != nil || se != nil || latest.Current.ETag != parsed.etag || current != seal {
					cancel()
					return
				}
			}
		}
	}()
	if download {
		first, e := readTerminalState(stdout)
		if e != nil || ctx.Err() != nil || first.State != "connected" {
			fail(502, "RFF_SSH_CONNECTION_FAILED")
			return
		}
		latest, e := store.Get()
		current, se := m.sealTerminal(h, id)
		if e != nil || se != nil || latest.Current.ETag != parsed.etag || current != seal {
			fail(409, "CATALOG_CHANGED")
			return
		}
		unlock()
		if !handshakeTimer.Stop() || ctx.Err() != nil {
			fail(502, "RFF_SSH_CONNECTION_FAILED")
			return
		}
		started, e := portableHTTPDownload(w, stdout, stdin, downloadRequest, archiveID)
		if e != nil {
			if started {
				panic(http.ErrAbortHandler)
			}
			w.Header().Del("Content-Length")
			w.Header().Del("Content-Disposition")
			fail(502, "RFF_DOWNLOAD_FAILED_OR_INTEGRITY_ERROR")
		}
		return
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() { _ = conn.Close(); _ = stdin.Close() })
	defer stop()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", terminalAccept(r.Header.Get("Sec-WebSocket-Key"))); err != nil || rw.Flush() != nil {
		return
	}

	go func() { _, _ = io.Copy(stdin, deadlineTerminalReader{rw.Reader, conn}); _ = stdin.Close(); cancel() }()
	first, err := readTerminalState(stdout)
	if err != nil || ctx.Err() != nil {
		return
	}
	latest, err = store.Get()
	current, se := m.sealTerminal(h, id)
	if err != nil || se != nil || latest.Current.ETag != parsed.etag || current != seal {
		return
	}
	unlock()
	if !handshakeTimer.Stop() || ctx.Err() != nil {
		return
	}
	writer := &terminalWriter{out: deadlineTerminalWriter{conn}}
	if writer.state(first.State, first.Error) != nil || first.State != "connected" {
		return
	}
	_, _ = io.Copy(deadlineTerminalWriter{conn}, stdout)
}

// Read-only exact query parameters: IDs/revision/geometry only.
type terminalQuery struct {
	id, etag   string
	cols, rows int
}

func parseTerminalQuery(raw string) (out terminalQuery, err error) {
	if len(raw) > 1024 {
		return out, errTerminalFrame
	}
	q, e := url.ParseQuery(raw)
	if e != nil || len(q) != 4 {
		return out, errTerminalFrame
	}
	for _, k := range []string{"connectionId", "etag", "cols", "rows"} {
		if len(q[k]) != 1 || q.Get(k) == "" {
			return out, errTerminalFrame
		}
	}
	out.id = q.Get("connectionId")
	out.etag = q.Get("etag")
	out.cols, e = strconv.Atoi(q.Get("cols"))
	if e != nil {
		return out, errTerminalFrame
	}
	out.rows, e = strconv.Atoi(q.Get("rows"))
	if e != nil || !rfsID.MatchString(out.id) || len(out.etag) > 128 || !terminalSize(out.cols, out.rows) {
		return out, errTerminalFrame
	}
	return out, nil
}

// Open exactly one SSH shell, with a pinned host key and the already validated
// profile. No command, port forwarding, local shell or auth fallback is used.
func runRemoteShell(ctx context.Context, conn net.Conn, in terminalInput, reader io.Reader, w *terminalWriter) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	fail := func(code string) { _ = w.state("error", code) }
	if !terminalSize(in.Cols, in.Rows) || in.SSH.Profile == nil || !validSSHProfile(*in.SSH.Profile) {
		fail("SSH_CREDENTIAL_REQUIRED")
		return
	}
	key, e := parseTrustKey(in.SSH.Key)
	if e != nil {
		fail("SSH_TRUST_REQUIRED")
		return
	}
	p := in.SSH.Profile
	var auth []ssh.AuthMethod
	if p.Method == "password" {
		auth = []ssh.AuthMethod{ssh.Password(p.Password)}
	} else {
		var signer ssh.Signer
		if p.Passphrase != "" {
			signer, e = ssh.ParsePrivateKeyWithPassphrase([]byte(p.PrivateKey), []byte(p.Passphrase))
		} else {
			signer, e = ssh.ParsePrivateKey([]byte(p.PrivateKey))
		}
		if e != nil {
			fail("SSH_PRIVATE_KEY_INVALID")
			return
		}
		auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	}
	var changed atomic.Bool
	cfg := &ssh.ClientConfig{User: p.Username, Auth: auth, HostKeyAlgorithms: append([]string(nil), sshHostAlgorithms...), HostKeyCallback: func(_ string, _ net.Addr, remote ssh.PublicKey) error {
		if !validHostKey(remote) || !bytes.Equal(key.Marshal(), remote.Marshal()) {
			changed.Store(true)
			return errHostKeyUntrusted
		}
		return nil
	}}
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	sc, ch, req, e := ssh.NewClientConn(conn, net.JoinHostPort(in.SSH.Binding.Host, strconv.Itoa(in.SSH.Binding.Port)), cfg)
	if e != nil {
		if changed.Load() {
			fail("SSH_HOST_KEY_CHANGED")
		} else {
			fail("SSH_AUTH_OR_HANDSHAKE_FAILED")
		}
		return
	}
	client := ssh.NewClient(sc, ch, req)
	defer client.Close()
	session, e := client.NewSession()
	if e != nil {
		fail("SSH_SESSION_FAILED")
		return
	}
	defer session.Close()
	input, e := session.StdinPipe()
	if e != nil {
		fail("SSH_SESSION_FAILED")
		return
	}
	defer input.Close()
	defer conn.Close() // unblock channel shutdown before closing session/client
	ready := make(chan struct{})
	output := terminalOutput{ctx: ctx, ready: ready, w: w}
	session.Stdout = output
	session.Stderr = output
	if session.RequestPty("xterm-256color", in.Rows, in.Cols, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}) != nil || session.Shell() != nil {
		fail("SSH_PTY_OR_SHELL_FAILED")
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if w.state("connected", "") != nil {
		return
	}
	close(ready)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			op, b, e := readTerminalFrame(reader)
			if e != nil {
				return
			}
			switch op {
			case 2:
				if len(b) > 0 {
					if _, e = input.Write(b); e != nil {
						return
					}
				}
			case 1:
				var msg struct {
					Type string `json:"type"`
					Cols int    `json:"cols"`
					Rows int    `json:"rows"`
				}
				if strictJSON(bytes.NewReader(b), &msg) != nil || msg.Type != "resize" || !terminalSize(msg.Cols, msg.Rows) {
					return
				}
				if session.WindowChange(msg.Rows, msg.Cols) != nil {
					return
				}
			case 8:
				_ = w.frame(8, []byte{3, 232})
				return
			case 9:
				if w.frame(10, b) != nil {
					return
				}
			case 10:
			}
		}
	}()
	exited := make(chan struct{})
	go func() { _ = session.Wait(); close(exited) }()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-exited:
			_ = w.state("closed", "")
			_ = w.frame(8, []byte{3, 232})
			return
		case <-tick.C:
			if w.frame(9, nil) != nil {
				return
			}
		}
	}
}
func localSSHTerminalHelper() error {
	if os.Geteuid() != 0 {
		return errSSHCredential
	}
	reader := bufio.NewReaderSize(os.Stdin, sshCredentialBodyLimit+2)
	raw, e := reader.ReadSlice('\n')
	var in terminalInput
	if e != nil || len(raw) > sshCredentialBodyLimit+1 || strictJSON(bytes.NewReader(raw), &in) != nil || !validHostBinding(in.SSH.Binding) || !terminalSize(in.Cols, in.Rows) || in.SSH.Profile == nil || !validSSHProfile(*in.SSH.Profile) {
		clear(raw)
		return errSSHCredential
	}
	clear(raw)
	w := &terminalWriter{out: os.Stdout}
	ctx, cancel := context.WithTimeout(context.Background(), terminalLifetime)
	defer cancel()
	// Resolution/TCP and SSH setup have bounded deadlines; the parent also kills the helper at its initial deadline.
	dialCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	ip, e := resolve(dialCtx, in.SSH.Binding.Host)
	if e != nil {
		return w.state("error", "RESOLVE_OR_ADDRESS_BLOCKED")
	}
	conn, e := (&net.Dialer{}).DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(in.SSH.Binding.Port)))
	if e != nil {
		return w.state("error", "TCP_FAILED")
	}
	stop()
	runRemoteShell(ctx, conn, in, reader, w)
	return nil
}

// Shell output cannot race ahead of the initial authenticated control frame.
type terminalOutput struct {
	ctx   context.Context
	ready <-chan struct{}
	w     *terminalWriter
}

func (o terminalOutput) Write(p []byte) (int, error) {
	select {
	case <-o.ctx.Done():
		return 0, o.ctx.Err()
	case <-o.ready:
		return o.w.Write(p)
	}
}

type terminalState struct {
	State string `json:"state"`
	Error string `json:"error"`
}

func readTerminalState(r io.Reader) (out terminalState, err error) {
	var h [2]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return out, e
	}
	if h[0] != 0x81 || h[1] > 125 || h[1] == 0 {
		return out, errTerminalFrame
	}
	p := make([]byte, int(h[1]))
	if _, e := io.ReadFull(r, p); e != nil {
		return out, e
	}
	if strictJSON(bytes.NewReader(p), &out) != nil {
		return out, errTerminalFrame
	}
	if out.State == "connected" && out.Error == "" {
		return out, nil
	}
	if out.State == "error" {
		switch out.Error {
		case "SSH_CREDENTIAL_REQUIRED", "SSH_TRUST_REQUIRED", "SSH_PRIVATE_KEY_INVALID", "SSH_HOST_KEY_CHANGED", "SSH_AUTH_OR_HANDSHAKE_FAILED", "SSH_SESSION_FAILED", "SSH_PTY_OR_SHELL_FAILED", "RESOLVE_OR_ADDRESS_BLOCKED", "TCP_FAILED":
			return out, nil
		}
	}
	return terminalState{}, errTerminalFrame
}

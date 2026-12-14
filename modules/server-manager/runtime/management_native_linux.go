package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// Native RFS transport uses only the saved HTTPS endpoint and the separate
// management credential. The browser never receives the VPS token.
func nativeMode(path string) string {
	switch path {
	case "/v1/management-terminal/ws":
		return "terminal"
	case "/v1/management-files/ws":
		return "files"
	case "/v1/management-proxy/ws":
		return "proxy"
	}
	return ""
}

func nativeOpen(ctx context.Context, b binding, token, mode, key string, q terminalQuery) (net.Conn, *bufio.Reader, string) {
	if !rfsToken.MatchString(token) {
		return nil, nil, "RFS_MANAGEMENT_TOKEN_REQUIRED"
	}
	ip, e := resolve(ctx, b.Host)
	if e != nil {
		return nil, nil, "RFS_NATIVE_UNAVAILABLE"
	}
	raw, e := (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(b.Port)))
	if e != nil {
		return nil, nil, "RFS_NATIVE_UNAVAILABLE"
	}
	conn := tls.Client(raw, &tls.Config{ServerName: b.Host, MinVersion: tls.VersionTLS12})
	fail := func(code string) (net.Conn, *bufio.Reader, string) { _ = conn.Close(); return nil, nil, code }
	_ = conn.SetDeadline(time.Now().Add(16 * time.Second))
	if e = conn.HandshakeContext(ctx); e != nil {
		return fail("RFS_NATIVE_TLS_FAILED")
	}
	target := "https://" + net.JoinHostPort(b.Host, strconv.Itoa(b.Port)) + "/api/v1/manage/native/" + mode + "?cols=" + strconv.Itoa(q.cols) + "&rows=" + strconv.Itoa(q.rows)
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if e != nil {
		return fail("RFS_NATIVE_UNAVAILABLE")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", key)
	if e = req.Write(conn); e != nil {
		return fail("RFS_NATIVE_UNAVAILABLE")
	}
	limited := &io.LimitedReader{R: conn, N: 16 << 10}
	reader := bufio.NewReader(limited)
	res, e := http.ReadResponse(reader, req)
	if e != nil {
		return fail("RFS_NATIVE_UNAVAILABLE")
	}
	if res.StatusCode != 101 {
		switch res.StatusCode {
		case 401:
			return fail("RFS_MANAGEMENT_AUTH_FAILED")
		case 403:
			return fail("RFS_FULL_ACCESS_DISABLED")
		case 404, 405:
			return fail("RFS_MANAGEMENT_UPDATE_REQUIRED")
		case 429, 409:
			return fail("RFS_NATIVE_BUSY")
		case 503:
			raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
			var body struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(raw, &body) == nil && body.Error == "RFS_NATIVE_SFTP_REQUIRED" {
				return fail(body.Error)
			}
		}
		return fail("RFS_NATIVE_UNAVAILABLE")
	}
	if !strings.EqualFold(res.Header.Get("Upgrade"), "websocket") || !headerToken(res.Header.Get("Connection"), "upgrade") || res.Header.Get("Sec-WebSocket-Accept") != terminalAccept(key) || res.Header.Get("Sec-WebSocket-Extensions") != "" || res.Header.Get("Sec-WebSocket-Protocol") != "" {
		return fail("RFS_NATIVE_UNAVAILABLE")
	}
	limited.N = 1 << 62
	_ = conn.SetDeadline(time.Time{})
	return conn, reader, ""
}

// Binary WebSocket transport for the existing SFTP client. The VPS launches
// its local sftp-server subprocess, not an SSH connection. Only binary data
// and standard WebSocket control frames are allowed on this internal link.
type nativeFileConn struct {
	net.Conn
	reader  io.Reader
	pending []byte
	mu      sync.Mutex
}

func (c *nativeFileConn) send(op byte, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var h [8]byte
	h[0] = 0x80 | op
	n := len(data)
	offset := 2
	if n < 126 {
		h[1] = 0x80 | byte(n)
	} else if n <= 65535 {
		h[1] = 0xfe
		binary.BigEndian.PutUint16(h[2:4], uint16(n))
		offset = 4
	} else {
		return errTerminalFrame
	}
	mask := h[offset : offset+4]
	if _, e := rand.Read(mask); e != nil {
		return e
	}
	frame := make([]byte, offset+4+n)
	copy(frame, h[:offset+4])
	for i, v := range data {
		frame[offset+4+i] = v ^ mask[i%4]
	}
	for len(frame) > 0 {
		n, e := c.Conn.Write(frame)
		if e != nil {
			return e
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}
func (c *nativeFileConn) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := len(p)
		if n > 32768 {
			n = 32768
		}
		if e := c.send(2, p[:n]); e != nil {
			return written, e
		}
		p = p[n:]
		written += n
	}
	return written, nil
}
func (c *nativeFileConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.pending) == 0 {
		var h [2]byte
		if _, e := io.ReadFull(c.reader, h[:]); e != nil {
			return 0, e
		}
		op := h[0] & 15
		n := uint64(h[1] & 127)
		if h[0]&0xf0 != 0x80 || h[1]&128 != 0 {
			return 0, errTerminalFrame
		}
		if n == 126 {
			var x [2]byte
			if _, e := io.ReadFull(c.reader, x[:]); e != nil {
				return 0, e
			}
			n = uint64(binary.BigEndian.Uint16(x[:]))
			if n < 126 {
				return 0, errTerminalFrame
			}
		} else if n == 127 {
			var x [8]byte
			if _, e := io.ReadFull(c.reader, x[:]); e != nil {
				return 0, e
			}
			n = binary.BigEndian.Uint64(x[:])
			if n < 65536 {
				return 0, errTerminalFrame
			}
		}
		if n > 65536 || op >= 8 && n > 125 {
			return 0, errTerminalFrame
		}
		data := make([]byte, int(n))
		if _, e := io.ReadFull(c.reader, data); e != nil {
			return 0, e
		}
		switch op {
		case 2:
			c.pending = data
		case 8:
			return 0, io.EOF
		case 9:
			if e := c.send(10, data); e != nil {
				return 0, e
			}
		case 10:
		default:
			return 0, errTerminalFrame
		}
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (m *monitor) managementNative(store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(status int, code string) { reply(w, r, status, map[string]string{"error": code}) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "RFS_ROOT_SESSION_REQUIRED")
		return
	}
	mode := nativeMode(r.URL.EscapedPath())
	q, e := parseTerminalQuery(r.URL.RawQuery)
	if mode == "" || e != nil || !terminalUpgrade(r) {
		fail(400, "TERMINAL_REQUEST_INVALID")
		return
	}
	slot := q.id + "/" + mode
	if !takeTerminal(slot) {
		fail(429, "TERMINAL_BUSY")
		return
	}
	defer releaseTerminal(slot)
	state, e := store.Get()
	if e != nil || state.Current.ETag != q.etag {
		fail(409, "CATALOG_CHANGED")
		return
	}
	b, ok := managementBinding(state, q.id)
	if !ok {
		fail(400, "RFS_HTTPS_CONNECTION_REQUIRED")
		return
	}
	token, e := m.managementStore().load(b)
	if e != nil {
		fail(403, "RFS_MANAGEMENT_TOKEN_REQUIRED")
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		fail(500, "TERMINAL_UPGRADE_UNAVAILABLE")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), terminalLifetime)
	defer cancel()
	key := r.Header.Get("Sec-WebSocket-Key")
	remote, reader, code := nativeOpen(ctx, b, token, mode, key, q)
	if remote != nil {
		defer remote.Close()
	}
	browser, rw, e := hijacker.Hijack()
	if e != nil {
		return
	}
	defer browser.Close()
	_ = browser.SetDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() {
		_ = browser.Close()
		if remote != nil {
			_ = remote.Close()
		}
	})
	defer stop()
	_ = browser.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, e = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", terminalAccept(key)); e != nil || rw.Flush() != nil {
		return
	}
	writer := &terminalWriter{out: deadlineTerminalWriter{browser}}
	if code != "" {
		_ = writer.state("error", code)
		return
	}
	// Stop active sessions when the RF catalogue or token is changed/revoked.
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				latest, err := store.Get()
				if err != nil || latest.Current.ETag != q.etag {
					cancel()
					return
				}
				current, ok := managementBinding(latest, q.id)
				if !ok {
					cancel()
					return
				}
				value, err := m.managementStore().load(current)
				if err != nil || value != token {
					cancel()
					return
				}
			}
		}
	}()
	if mode == "files" {
		stream := &nativeFileConn{Conn: remote, reader: reader}
		_ = stream.SetDeadline(time.Now().Add(16 * time.Second))
		client, e := sftp.NewClientPipe(stream, stream, sftp.MaxPacket(32768), sftp.UseConcurrentReads(false), sftp.UseConcurrentWrites(false))
		if e != nil {
			_ = writer.state("error", "RFS_NATIVE_UNAVAILABLE")
			return
		}
		defer client.Close()
		_ = stream.SetDeadline(time.Time{})
		_ = serveSFTP(ctx, stream, client, rw.Reader, writer)
		return
	}
	// The VPS and the existing browser use identical RFC6455 terminal/RPC
	// frames. The relay never interprets or executes terminal input locally.
	go func() { _, _ = io.Copy(deadlineTerminalWriter{remote}, rw.Reader); cancel() }()
	_, _ = io.Copy(deadlineTerminalWriter{browser}, reader)
}

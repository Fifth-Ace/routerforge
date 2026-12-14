package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"golang.org/x/crypto/ssh"
)

const portableCommand = "/opt/routerforge-server/manager.sh backup portable-stream"
const portableChunk = 16 << 10
const portableWindow = 1 << 20
const portableMaxSize = int64(1<<53 - 1)

func portableProfile(value string) bool {
	if len(value) == 0 || len(value) > 48 {
		return false
	}
	for i, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || i > 0 && (r == '_' || r == '-')) {
			return false
		}
	}
	return true
}
func portableStorage(value string) bool {
	return value == "server" || strings.HasPrefix(value, "nas:") && portableProfile(strings.TrimPrefix(value, "nas:"))
}

// The stream is admitted only by the existing HTTPS credential route. Nothing
// from the request is interpolated into a command or filesystem path.
func portableRequest(raw []byte) (action string, size int64, ok bool) {
	if len(raw) == 0 || len(raw) > 4095 {
		return
	}
	v, e := contract.Decode(raw)
	if e != nil {
		return
	}
	m, yes := v.(map[string]any)
	if !yes {
		return
	}
	action, yes = m["action"].(string)
	if !yes {
		return
	}
	validHex := func(v any, n int) bool {
		s, ok := v.(string)
		if !ok || len(s) != n || strings.ToLower(s) != s {
			return false
		}
		_, e := hex.DecodeString(s)
		return e == nil
	}
	validKey := func() bool { k, present := m["key"]; return present && (k == nil || validHex(k, 64)) }
	storageFields := 0
	if value, present := m["storage"]; present {
		storage, ok := value.(string)
		if !ok || !portableStorage(storage) {
			return action, 0, false
		}
		storageFields = 1
	}
	switch action {
	case "portable-download":
		ok = len(m) == 2+storageFields && validHex(m["id"], 32)
	case "portable-export", "portable-export-start":
		profile, p := m["profile"].(string)
		compression, c := m["compression"].(string)
		ok = len(m) == 5+storageFields && p && c && portableProfile(profile) && validHex(m["snapshot"], 64) && validKey() && (compression == "fast" || compression == "balanced" || compression == "maximum") && (action != "portable-export-start" || storageFields == 1)
	case "portable-import":
		// Decode exact integer from raw (contract's number representation is not assumed).
		var req struct {
			Size int64 `json:"size"`
		}
		if json.Unmarshal(raw, &req) != nil {
			return
		}
		size = req.Size
		ok = len(m) == 3+storageFields && validKey() && size > 0 && size <= portableMaxSize
	}
	return
}

func portableLine(r *bufio.Reader) ([]byte, error) {
	line, e := r.ReadSlice('\n')
	if e != nil || len(line) > 4096 {
		return nil, errors.New("RFF_RESPONSE_INVALID")
	}
	return line, nil
}
func portableFrame(w *terminalWriter, state string, size int64) error {
	data, _ := json.Marshal(struct {
		State string `json:"state"`
		Size  int64  `json:"size"`
	}{state, size})
	return w.frame(1, data)
}
func portableRead(r io.Reader) (byte, []byte, error) {
	for {
		op, p, e := readTerminalFrame(r)
		if e != nil || op != 1 || !bytes.Equal(p, []byte("ping")) {
			return op, p, e
		}
	}
}
func portableAck(r io.Reader) error {
	op, p, e := portableRead(r)
	if e != nil {
		return e
	}
	if op != 1 || !bytes.Equal(p, []byte("ack")) {
		return errors.New("RFF_ACK_INVALID")
	}
	return nil
}
func servePortableBackup(ctx context.Context, conn net.Conn, client *ssh.Client, r io.Reader, w *terminalWriter, raw []byte, action string, size int64) error {
	fail := func() error { return w.state("error", "RFF_TRANSFER_FAILED_OR_RFS_UPDATE_REQUIRED") }
	// Transfer ends on cancellation, disconnect, remote failure or completion; not an interactive lifetime.
	_ = conn.SetDeadline(time.Time{})
	s, e := client.NewSession()
	if e != nil {
		return fail()
	}
	defer s.Close()
	in, e := s.StdinPipe()
	if e != nil {
		return fail()
	}
	defer in.Close()
	out, e := s.StdoutPipe()
	if e != nil {
		return fail()
	}
	s.Stderr = io.Discard
	if e = s.Start(portableCommand); e != nil {
		return fail()
	}
	request := append(append([]byte(nil), raw...), '\n')
	n, err := in.Write(request)
	clear(request)
	if err != nil || n != len(request) {
		return fail()
	}
	if action == "portable-import" {
		if e = portableFrame(w, "ready", size); e != nil {
			return e
		}
		for sent := int64(0); sent < size; {
			op, block, err := portableRead(r)
			if err != nil {
				return err
			}
			if op != 2 || len(block) == 0 || len(block) > portableChunk || int64(len(block)) != min(int64(portableChunk), size-sent) {
				return fail()
			}
			n, err := in.Write(block)
			if err != nil || n != len(block) {
				return fail()
			}
			sent += int64(n)
			if sent%portableWindow == 0 || sent == size {
				if e = portableFrame(w, "ack", sent); e != nil {
					return e
				}
			}
		}
	}
	if e = in.Close(); e != nil {
		return fail()
	}
	br := bufio.NewReaderSize(out, 4096)
	line, e := portableLine(br)
	if e != nil {
		return fail()
	}
	if action == "portable-download" {
		var meta struct {
			Size int64 `json:"size"`
		}
		if strictJSON(bytes.NewReader(line), &meta) != nil || meta.Size <= 0 || meta.Size > portableMaxSize {
			return fail()
		}
		if e = portableFrame(w, "meta", meta.Size); e != nil {
			return e
		}
		buf := make([]byte, portableChunk)
		for remaining := meta.Size; remaining > 0; {
			n := int64(len(buf))
			if n > remaining {
				n = remaining
			}
			if _, e = io.ReadFull(br, buf[:n]); e != nil {
				return fail()
			}
			if e = w.frame(2, buf[:n]); e != nil {
				return e
			}
			remaining -= n
			if (meta.Size-remaining)%portableWindow == 0 || remaining == 0 {
				if e = portableAck(r); e != nil {
					return e
				}
			}
		}
	} else {
		var result struct {
			ID    string `json:"id"`
			Bytes int64  `json:"bytes"`
		}
		if strictJSON(bytes.NewReader(line), &result) != nil || len(result.ID) != 32 || result.Bytes <= 0 || result.Bytes > portableMaxSize {
			return fail()
		}
		if _, e = hex.DecodeString(result.ID); e != nil {
			return fail()
		}
		// No success until remote process exits successfully.
	}
	if _, e = br.ReadByte(); e != io.EOF {
		return fail()
	}
	if e = s.Wait(); e != nil || ctx.Err() != nil {
		return fail()
	}
	if e = w.state("closed", ""); e != nil {
		return e
	}
	return w.frame(8, []byte{3, 232})
}

// Native browser downloads reuse the same isolated worker and framed pipe.
// This pipe is local IPC, not a network WebSocket. A zero mask is sufficient
// for the worker's existing client-frame parser.
func portableClientFrame(dst io.Writer, payload []byte) error {
	if len(payload) > 4095 {
		return errTerminalFrame
	}
	head := []byte{0x81, 0x80 | byte(len(payload))}
	if len(payload) >= 126 {
		head = []byte{0x81, 0xfe, byte(len(payload) >> 8), byte(len(payload))}
	}
	packet := append(append(head, 0, 0, 0, 0), payload...)
	n, e := dst.Write(packet)
	if e == nil && n != len(packet) {
		e = io.ErrShortWrite
	}
	return e
}
func portableWorkerFrame(src io.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, e := io.ReadFull(src, h[:]); e != nil {
		return 0, nil, e
	}
	if h[0]&0xf0 != 0x80 || h[1]&0x80 != 0 {
		return 0, nil, errTerminalFrame
	}
	op := h[0] & 15
	n := int(h[1])
	if n == 126 {
		var b [2]byte
		if _, e := io.ReadFull(src, b[:]); e != nil {
			return 0, nil, e
		}
		n = int(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		return 0, nil, errTerminalFrame
	}
	if n == 0 || n > portableChunk || (op != 1 && op != 2 && op != 8) || op == 8 && n > 125 {
		return 0, nil, errTerminalFrame
	}
	p := make([]byte, n)
	_, e := io.ReadFull(src, p)
	return op, p, e
}

// The final data block stays buffered until the SSH worker has checked the
// archive's digest, received physical EOF and exited successfully. Therefore a
// corrupt or interrupted transfer cannot finish the advertised Content-Length.
func portableHTTPDownload(w http.ResponseWriter, src io.Reader, dst io.Writer, raw []byte, id string) (started bool, err error) {
	if err = portableClientFrame(dst, raw); err != nil {
		return
	}
	op, data, e := portableWorkerFrame(src)
	var meta struct {
		State string `json:"state"`
		Size  int64  `json:"size"`
	}
	if e != nil || op != 1 || strictJSON(bytes.NewReader(data), &meta) != nil || meta.State != "meta" || meta.Size <= 0 || meta.Size > portableMaxSize {
		return false, errors.New("RFF_DOWNLOAD_FAILED")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="server-`+id+`.rff"`)
	w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
	w.Header().Set("Cache-Control", "no-store")
	var last []byte
	for received := int64(0); received < meta.Size; {
		op, block, e := portableWorkerFrame(src)
		if e != nil || op != 2 || int64(len(block)) != min(int64(portableChunk), meta.Size-received) {
			return started, errors.New("RFF_DOWNLOAD_INTERRUPTED")
		}
		received += int64(len(block))
		if received == meta.Size {
			last = block
		} else {
			started = true
			n, e := w.Write(block)
			if e != nil {
				return started, e
			}
			if n != len(block) {
				return started, io.ErrShortWrite
			}
		}
		if received%portableWindow == 0 || received == meta.Size {
			if e = portableClientFrame(dst, []byte("ack")); e != nil {
				return started, e
			}
		}
	}
	op, data, e = portableWorkerFrame(src)
	var state terminalState
	if e != nil || op != 1 || strictJSON(bytes.NewReader(data), &state) != nil || state.State != "closed" || state.Error != "" {
		return started, errors.New("RFF_DOWNLOAD_INTEGRITY_FAILED")
	}
	op, data, e = portableWorkerFrame(src)
	if e != nil || op != 8 || !bytes.Equal(data, []byte{3, 232}) {
		return started, errors.New("RFF_DOWNLOAD_INTERRUPTED")
	}
	started = true
	n, e := w.Write(last)
	if e == nil && n != len(last) {
		e = io.ErrShortWrite
	}
	return started, e
}

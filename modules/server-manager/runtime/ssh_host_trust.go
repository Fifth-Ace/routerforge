package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/crypto/ssh"
)

// Separate from the encrypted RFS vault: public host keys must not be mistaken
// for legacy tokens or participate in vault key creation. Not portable/synced.
const sshTrustDir = "/opt/etc/routerforge-server-manager-ssh-trust"
const sshTrustLimit = 8192

var errHostKeyObserved = errors.New("SSH_HOST_KEY_OBSERVED_ABORT_AUTH")
var errHostKeyUntrusted = errors.New("SSH_HOST_KEY_UNTRUSTED_OR_CHANGED")
var fingerprintPattern = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

// Limit this stage to raw Ed25519 keys; no RSA/DSA or certificates.
var sshHostAlgorithms = []string{ssh.KeyAlgoED25519}

type hostTrustRecord struct {
	Version   int     `json:"version"`
	Binding   binding `json:"binding"`
	PublicKey []byte  `json:"publicKey"`
}

type hostTrustRequest struct {
	ConnectionID string `json:"connectionId"`
	ETag         string `json:"etag"`
	Action       string `json:"action"`
	Confirm      string `json:"confirm"`
	Fingerprint  string `json:"fingerprint"`
}

type hostTrustResult struct {
	State               string `json:"state"`
	Host                string `json:"host,omitempty"`
	Port                int    `json:"port,omitempty"`
	Enabled             bool   `json:"enabled"`
	StoredFingerprint   string `json:"storedFingerprint,omitempty"`
	StoredAlgorithm     string `json:"storedAlgorithm,omitempty"`
	ObservedFingerprint string `json:"observedFingerprint,omitempty"`
	ObservedAlgorithm   string `json:"observedAlgorithm,omitempty"`
}

type hostTrust struct {
	mu      sync.Mutex
	dir     string
	observe func(context.Context, binding) (ssh.PublicKey, error)
}

func newHostTrust() *hostTrust {
	return &hostTrust{dir: sshTrustDir, observe: observeSSHHostKeyIsolated}
}

func validHostBinding(b binding) bool {
	return rfsID.MatchString(b.ConnectionID) && rfsID.MatchString(b.DeviceID) && rfsID.MatchString(b.EndpointID) && b.Host != "" && len(b.Host) <= 253 && b.Port > 0 && b.Port <= 65535
}

// Only a validated catalogue can select a target. No host/port in the action
// body, no reverse proxy, no monitor probes and no cross-connection fallback.
func sshConnectionBinding(s contract.State, id string) (b binding, enabled, ok bool) {
	if contract.ValidateCatalog(s.Current.Catalog) != nil {
		return b, false, false
	}
	var doc struct {
		Devices     []device
		Connections []checkConnection
	}
	if json.Unmarshal(s.Current.Catalog, &doc) != nil {
		return b, false, false
	}
	for _, c := range doc.Connections {
		if c.ID != id || len(c.Endpoints) != 1 {
			continue
		}
		if !(c.Protocol == "ssh" && c.AdapterID == "ssh-linux" && c.Purpose == "terminal") && !(c.Protocol == "sftp" && c.AdapterID == "sftp" && c.Purpose == "files") {
			continue
		}
		ep := c.Endpoints[0]
		if ep.Scheme != "ssh" || ep.TrustProfileRef != nil || ep.PublicPath != "" {
			continue
		}
		b = bind(c)
		if !validHostBinding(b) {
			return binding{}, false, false
		}
		for _, d := range doc.Devices {
			if d.ID == c.DeviceID {
				return b, c.Enabled && d.Enabled, true
			}
		}
	}
	return binding{}, false, false
}

// Reject unexpected encodings before parsing locally stored or helper data.
func parseTrustKey(raw []byte) (ssh.PublicKey, error) {
	if len(raw) != 51 || !bytes.Equal(raw[:19], []byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20")) {
		return nil, errHostKeyUntrusted
	}
	key, err := ssh.ParsePublicKey(raw)
	if err != nil || !validHostKey(key) || !bytes.Equal(key.Marshal(), raw) {
		return nil, errHostKeyUntrusted
	}
	return key, nil
}

func validHostKey(k ssh.PublicKey) bool {
	return k != nil && k.Type() == ssh.KeyAlgoED25519 && len(k.Marshal()) == 51
}

// Run untrusted handshake parsing outside the management daemon. The existing
// safety executor kills the owned helper at its hard deadline, including CPU
// stalls not interrupted by a socket deadline. No credentials enter the helper.
func observeSSHHostKeyIsolated(ctx context.Context, b binding) (ssh.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil || !validHostBinding(b) {
		return nil, errHostKeyUntrusted
	}
	cmd, err := safety.CommandContext(ctx, exe, "--ssh-probe-helper-host", b.Host, "--ssh-probe-helper-port", strconv.Itoa(b.Port))
	if err != nil {
		return nil, errHostKeyUntrusted
	}
	raw, err := cmd.Output()
	if err != nil || ctx.Err() != nil {
		return nil, errHostKeyUntrusted
	}
	return parseTrustKey(raw)
}

// Abort inside the verified key exchange callback; ssh.NewClientConn never
// enters user authentication or creates a usable SSH session. No credentials.
func inspectSSHConnection(ctx context.Context, conn net.Conn, addr string) (ssh.PublicKey, error) {
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil || conn.SetDeadline(deadline) != nil {
		return nil, errHostKeyUntrusted
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var observed ssh.PublicKey
	cfg := &ssh.ClientConfig{User: "routerforge-host-key-probe", HostKeyAlgorithms: append([]string(nil), sshHostAlgorithms...), HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if !validHostKey(key) {
			return errHostKeyUntrusted
		}
		observed = key
		return errHostKeyObserved
	}}
	client, _, _, err := ssh.NewClientConn(conn, addr, cfg)
	if client != nil {
		_ = client.Close()
	}
	if !errors.Is(err, errHostKeyObserved) || observed == nil || ctx.Err() != nil {
		return nil, errHostKeyUntrusted
	}
	return observed, nil
}

func observeSSHHostKey(ctx context.Context, b binding) (ssh.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ip, err := resolve(ctx, b.Host)
	if err != nil {
		return nil, errHostKeyUntrusted
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(b.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errHostKeyUntrusted
	}
	return inspectSSHConnection(ctx, conn, net.JoinHostPort(b.Host, strconv.Itoa(b.Port)))
}

func (h *hostTrust) recordPath(id string) string { return filepath.Join(h.dir, id+".json") }

// The caller holds h.mu. Missing means no trust, malformed means fail closed.
func (h *hostTrust) load(id string) (hostTrustRecord, ssh.PublicKey, error) {
	var record hostTrustRecord
	if !rfsID.MatchString(id) {
		return record, nil, errHostKeyUntrusted
	}
	if _, e := os.Lstat(h.dir); os.IsNotExist(e) {
		return record, nil, nil
	} else if e != nil {
		return record, nil, errHostKeyUntrusted
	}
	if (credentialStore{dir: h.dir}).directory(false) != nil {
		return record, nil, errHostKeyUntrusted
	}
	raw, e := readPrivate(h.recordPath(id), sshTrustLimit)
	if os.IsNotExist(e) {
		return record, nil, nil
	}
	if e != nil || strictJSON(bytes.NewReader(raw), &record) != nil || record.Version != 1 || record.Binding.ConnectionID != id || !validHostBinding(record.Binding) {
		return record, nil, errHostKeyUntrusted
	}
	key, e := parseTrustKey(record.PublicKey)
	if e != nil || !validHostKey(key) || !bytes.Equal(key.Marshal(), record.PublicKey) {
		return record, nil, errHostKeyUntrusted
	}
	return record, key, nil
}

// Reusable fail-closed callback for future terminal/SFTP clients. No session
// creation exists in this stage. Future callers must also enforce current
// catalogue authorization and use the same pinned network target.
func (h *hostTrust) trustedHostKeyCallback(b binding) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		r, stored, e := h.load(b.ConnectionID)
		if e != nil || stored == nil || r.Binding != b || !validHostKey(key) || !bytes.Equal(stored.Marshal(), key.Marshal()) {
			return errHostKeyUntrusted
		}
		return nil
	}
}

func (h *hostTrust) action(store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(code int, label string) { reply(w, r, code, map[string]string{"error": label}) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "SSH_ROOT_SESSION_REQUIRED")
		return
	}
	var a hostTrustRequest
	media, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	rawRequest, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	_, decodeErr := contract.Decode(rawRequest)
	if mediaErr != nil || media != "application/json" || readErr != nil || decodeErr != nil || strictJSON(bytes.NewReader(rawRequest), &a) != nil || !rfsID.MatchString(a.ConnectionID) || a.Confirm != a.ConnectionID || a.ETag == "" {
		fail(400, "SSH_INVALID_REQUEST")
		return
	}
	switch a.Action {
	case "status", "probe":
		if a.Fingerprint != "" {
			fail(400, "SSH_INVALID_REQUEST")
			return
		}
	case "trust", "forget":
		if !fingerprintPattern.MatchString(a.Fingerprint) {
			fail(400, "SSH_FINGERPRINT_REQUIRED")
			return
		}
	default:
		fail(400, "SSH_INVALID_REQUEST")
		return
	}
	// Never queue unbounded handshake work or race local trust mutations.
	if !h.mu.TryLock() {
		fail(429, "SSH_TRUST_BUSY")
		return
	}
	defer h.mu.Unlock()
	s, e := store.Get()
	if e != nil || s.Current.ETag != a.ETag {
		fail(409, "SSH_CATALOG_CHANGED")
		return
	}
	b, enabled, ok := sshConnectionBinding(s, a.ConnectionID)
	record, stored, e := h.load(a.ConnectionID)
	if e != nil {
		fail(503, "SSH_TRUST_STORE_UNAVAILABLE")
		return
	}
	if !ok && (stored == nil || (a.Action != "status" && a.Action != "forget")) {
		fail(400, "SSH_CONNECTION_REQUIRED")
		return
	}
	out := hostTrustResult{State: "untrusted", Enabled: ok && enabled}
	if ok {
		out.Host, out.Port = b.Host, b.Port
	} else {
		out.Host, out.Port = record.Binding.Host, record.Binding.Port
	}
	if stored != nil {
		out.StoredFingerprint, out.StoredAlgorithm = ssh.FingerprintSHA256(stored), stored.Type()
		out.State = "trusted"
		if !ok || record.Binding != b {
			out.State = "binding-changed"
		}
	}
	if a.Action == "status" {
		reply(w, r, 200, out)
		return
	}
	if a.Action == "forget" {
		if r.Context().Err() != nil {
			fail(409, "SSH_REQUEST_CANCELLED")
			return
		}
		if stored == nil || a.Fingerprint != out.StoredFingerprint {
			fail(409, "SSH_STORED_FINGERPRINT_CHANGED")
			return
		}
		if os.Remove(h.recordPath(a.ConnectionID)) != nil || syncVaultDir(h.dir) != nil {
			fail(503, "SSH_TRUST_STORE_UNAVAILABLE")
			return
		}
		out.State, out.StoredFingerprint, out.StoredAlgorithm = "untrusted", "", ""
		reply(w, r, 200, out)
		return
	}
	if !ok || !enabled {
		fail(409, "SSH_CONNECTION_DISABLED")
		return
	}
	if a.Action == "trust" && stored != nil {
		fail(409, "SSH_EXPLICIT_FORGET_REQUIRED")
		return
	}
	key, e := h.observe(r.Context(), b)
	if e != nil || !validHostKey(key) {
		fail(502, "SSH_HOST_KEY_PROBE_FAILED")
		return
	}
	// Bind observation and mutation to the same current revision. A later
	// edit is still fail-closed because the complete binding is persisted.
	current, e := store.Get()
	if e != nil || current.Current.ETag != a.ETag {
		fail(409, "SSH_CATALOG_CHANGED")
		return
	}
	out.ObservedFingerprint, out.ObservedAlgorithm = ssh.FingerprintSHA256(key), key.Type()
	if a.Action == "probe" {
		if stored != nil && record.Binding == b {
			out.State = "changed"
			if bytes.Equal(stored.Marshal(), key.Marshal()) {
				out.State = "match"
			}
		}
		reply(w, r, 200, out)
		return
	}
	if r.Context().Err() != nil {
		fail(409, "SSH_REQUEST_CANCELLED")
		return
	}
	if a.Fingerprint != out.ObservedFingerprint {
		fail(409, "SSH_OBSERVED_FINGERPRINT_CHANGED")
		return
	}
	if (credentialStore{dir: h.dir}).directory(true) != nil {
		fail(503, "SSH_TRUST_STORE_UNAVAILABLE")
		return
	}
	raw, e := json.Marshal(hostTrustRecord{Version: 1, Binding: b, PublicKey: key.Marshal()})
	if e != nil || len(raw) > sshTrustLimit || writePrivate(h.dir, h.recordPath(a.ConnectionID), raw) != nil {
		fail(503, "SSH_TRUST_STORE_UNAVAILABLE")
		return
	}
	out.State, out.StoredFingerprint, out.StoredAlgorithm = "match", out.ObservedFingerprint, out.ObservedAlgorithm
	reply(w, r, 200, out)
}

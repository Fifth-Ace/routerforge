package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/crypto/ssh"
)

// One manually requested operation at a time; no automatic SSH login, no shell,
// no persistent session or remote command. Results contain only fixed labels.
var manualCheckMu sync.Mutex

type manualResult struct {
	Status         string    `json:"status"`
	At             time.Time `json:"at"`
	LatencyMs      int64     `json:"latencyMs"`
	Resolution     string    `json:"resolution,omitempty"`
	TCP            string    `json:"tcp,omitempty"`
	Trust          string    `json:"trust,omitempty"`
	Credentials    string    `json:"credentials,omitempty"`
	Authentication string    `json:"authentication,omitempty"`
	Session        string    `json:"session,omitempty"`
	Error          string    `json:"error,omitempty"`
	HTTPStatus     int       `json:"httpStatus,omitempty"`
}

type sshCheckInput struct {
	Binding     binding               `json:"binding"`
	Key         []byte                `json:"key"`
	Profile     *sshCredentialProfile `json:"profile"`
	Trust       string                `json:"trust"`
	Credentials string                `json:"credentials"`
}

// Caller holds trust.mu and vaultMu, in that order. Never return credential
// material from this function via the HTTP API.
func sshCheckSnapshot(h *hostTrust, s credentialStore, b binding) (sshCheckInput, string) {
	in := sshCheckInput{Binding: b, Trust: "untrusted", Credentials: "missing"}
	tr, key, err := h.load(b.ConnectionID)
	if err != nil {
		in.Trust = "error"
		return in, "SSH_TRUST_STORE_UNAVAILABLE"
	}
	if key != nil {
		if tr.Binding == b {
			in.Trust = "trusted"
			in.Key = key.Marshal()
		} else {
			in.Trust = "binding-changed"
		}
	}
	rec, p, rev, err := s.readSSH(b.ConnectionID)
	if err != nil {
		in.Credentials = "error"
		return in, "SSH_CREDENTIAL_UNAVAILABLE"
	}
	if rev != "" {
		in.Credentials = "binding-changed"
		if in.Trust == "trusted" && rec.Binding == b && rec.Fingerprint == ssh.FingerprintSHA256(key) {
			in.Credentials = "stored"
			in.Profile = &p
		}
	}
	return in, ""
}

func (h *hostTrust) summary(s credentialStore, state contract.State, c *connection) {
	if c.Protocol != "ssh" || c.AdapterID != "ssh-linux" {
		return
	}
	b, _, ok := sshConnectionBinding(state, c.ID)
	if !ok {
		return
	}
	if !h.mu.TryLock() {
		return
	}
	defer h.mu.Unlock()
	if !vaultMu.TryLock() {
		return
	}
	defer vaultMu.Unlock()
	in, _ := sshCheckSnapshot(h, s, b)
	c.SSHTrust, c.SSHProfile = in.Trust, in.Credentials
}

func initialSSHResult(in sshCheckInput) manualResult {
	return manualResult{Status: "attention", At: time.Now().UTC(), Resolution: "unknown", TCP: "unknown", Trust: in.Trust, Credentials: in.Credentials, Authentication: "not-checked", Session: "closed"}
}

// The callback is reached only after the SSH library verifies the server's
// signature. No credential may be offered before the exact public key matches.
func authenticateSSH(ctx context.Context, conn net.Conn, in sshCheckInput, out manualResult) manualResult {
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil || conn.SetDeadline(deadline) != nil {
		out.Status = "down"
		out.Error = "SSH_TIMEOUT"
		return out
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var pinned ssh.PublicKey
	if len(in.Key) > 0 {
		var err error
		pinned, err = parseTrustKey(in.Key)
		if err != nil {
			out.Error = "SSH_TRUST_STORE_UNAVAILABLE"
			return out
		}
	}
	user := "routerforge-host-key-probe"
	var methods []ssh.AuthMethod
	var attempted, observed atomic.Bool
	var keyState atomic.Int32
	if in.Profile != nil && pinned != nil {
		p := in.Profile
		if !validSSHProfile(*p) {
			out.Error = "SSH_CREDENTIAL_UNAVAILABLE"
			return out
		}
		user = p.Username
		if p.Method == "password" {
			methods = []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) { attempted.Store(true); return p.Password, nil })}
		} else {
			var signer ssh.Signer
			var err error
			if p.Passphrase != "" {
				signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(p.PrivateKey), []byte(p.Passphrase))
			} else {
				signer, err = ssh.ParsePrivateKey([]byte(p.PrivateKey))
			}
			if err != nil {
				out.Error = "SSH_PRIVATE_KEY_INVALID"
				return out
			}
			methods = []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) { attempted.Store(true); return []ssh.Signer{signer}, nil })}
		}
	}
	cfg := &ssh.ClientConfig{User: user, Auth: methods, HostKeyAlgorithms: append([]string(nil), sshHostAlgorithms...), HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		observed.Store(true)
		if !validHostKey(key) {
			keyState.Store(2)
			return errHostKeyUntrusted
		}
		if pinned == nil {
			return errHostKeyUntrusted
		}
		if !bytes.Equal(key.Marshal(), pinned.Marshal()) {
			keyState.Store(2)
			return errHostKeyUntrusted
		}
		keyState.CompareAndSwap(0, 1)
		if in.Profile == nil {
			return errHostKeyObserved
		}
		return nil
	}}
	c, _, _, err := ssh.NewClientConn(conn, net.JoinHostPort(in.Binding.Host, strconv.Itoa(in.Binding.Port)), cfg)
	if c != nil {
		_ = c.Close()
	}
	switch keyState.Load() {
	case 1:
		out.Trust = "match"
	case 2:
		out.Trust = "changed"
	}
	if ctx.Err() != nil {
		out.Status = "down"
		out.Error = "SSH_TIMEOUT"
		return out
	}
	if err == nil && out.Trust == "match" && in.Profile != nil {
		out.Status = "up"
		out.Authentication = "ok"
		if !attempted.Load() {
			out.Authentication = "not-required"
		}
		return out
	}
	switch {
	case out.Trust == "changed":
		out.Error = "SSH_HOST_KEY_CHANGED"
	case pinned == nil && observed.Load():
		out.Error = "SSH_TRUST_REQUIRED"
	case out.Trust == "match" && in.Profile == nil:
		out.Error = "SSH_CREDENTIAL_REQUIRED"
	case out.Trust == "match":
		// x/crypto does not expose a typed client authentication rejection. Never
		// return server-controlled error strings or claim the password was wrong.
		out.Authentication = "failed"
		out.Error = "SSH_AUTH_OR_HANDSHAKE_FAILED"
	default:
		out.Status = "down"
		out.Error = "SSH_HANDSHAKE_FAILED"
	}
	return out
}

func runSSHCheck(ctx context.Context, in sshCheckInput) (out manualResult) {
	start := time.Now()
	defer func() { out.At = start.UTC(); out.LatencyMs = time.Since(start).Milliseconds() }()
	out = initialSSHResult(in)
	ip, err := resolve(ctx, in.Binding.Host)
	if err != nil {
		out.Status = "down"
		out.Resolution = "failed"
		out.Error = "RESOLVE_OR_ADDRESS_BLOCKED"
		return out
	}
	out.Resolution = "ok"
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(in.Binding.Port)))
	if err != nil {
		out.Status = "down"
		out.TCP = "failed"
		out.Error = "TCP_FAILED"
		return out
	}
	out.TCP = "ok"
	return authenticateSSH(ctx, conn, in, out)
}

// Only the already-authorized daemon supplies stdin. Neither argv nor env
// contains secrets. The helper is killed at the hard deadline by safety.
func localSSHAuthHelper() error {
	if os.Geteuid() != 0 {
		return errSSHCredential
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, sshCredentialBodyLimit+1))
	defer clear(raw)
	var in sshCheckInput
	if err != nil || len(raw) > sshCredentialBodyLimit || strictJSON(bytes.NewReader(raw), &in) != nil || !validHostBinding(in.Binding) {
		return errSSHCredential
	}
	if in.Profile != nil && (len(in.Key) == 0 || !validSSHProfile(*in.Profile)) {
		return errSSHCredential
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return json.NewEncoder(os.Stdout).Encode(runSSHCheck(ctx, in))
}

func isolatedSSHCheck(ctx context.Context, in sshCheckInput) manualResult {
	out := initialSSHResult(in)
	start := time.Now()
	fail := func() manualResult {
		out = initialSSHResult(in)
		out.Status = "down"
		out.Error = "SSH_WORKER_TIMEOUT_OR_FAILED"
		out.LatencyMs = time.Since(start).Milliseconds()
		return out
	}
	exe, err := os.Executable()
	if err != nil {
		return fail()
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return fail()
	}
	defer clear(raw)
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	cmd, err := safety.CommandContext(ctx, exe, "--ssh-auth-helper")
	if err != nil {
		return fail()
	}
	cmd.Stdin = bytes.NewReader(raw)
	b, err := cmd.Output()
	if err != nil || ctx.Err() != nil || len(b) > 4096 || strictJSON(bytes.NewReader(b), &out) != nil {
		return fail()
	}
	return out
}

// Select one existing enabled connection, including disabled polling policies.
// This does not create or alter any monitoring policy or history.
func manualTarget(s contract.State, id string) (target, bool) {
	if contract.ValidateCatalog(s.Current.Catalog) != nil {
		return target{}, false
	}
	var doc struct {
		Devices     []device
		Connections []struct {
			checkConnection
			Transport string
		}
	}
	if json.Unmarshal(s.Current.Catalog, &doc) != nil {
		return target{}, false
	}
	enabled := map[string]bool{}
	for _, d := range doc.Devices {
		enabled[d.ID] = d.Enabled
	}
	for _, row := range doc.Connections {
		c := row.checkConnection
		if c.ID != id || !c.Enabled || !enabled[c.DeviceID] || len(c.Endpoints) == 0 {
			continue
		}
		if c.Protocol == "ssh" {
			if row.Transport != "direct" || c.AdapterID != "ssh-linux" || c.Purpose != "terminal" || len(c.Endpoints) != 1 || c.CredentialRef != nil {
				return target{}, false
			}
			if _, on, ok := sshConnectionBinding(s, id); !ok || !on {
				return target{}, false
			}
		} else {
			if c.Purpose != "monitor" {
				return target{}, false
			}
			switch c.Protocol {
			case "icmp", "tcp", "http", "https":
			default:
				return target{}, false
			}
			if c.AdapterID == "rfs-api" && !rfsConnection(c) {
				return target{}, false
			}
		}
		sort.Slice(c.Endpoints, func(i, j int) bool {
			if c.Endpoints[i].Priority == c.Endpoints[j].Priority {
				return c.Endpoints[i].ID < c.Endpoints[j].ID
			}
			return c.Endpoints[i].Priority < c.Endpoints[j].Priority
		})
		return target{C: c, P: checkPolicy{TimeoutMs: 5000}, E: c.Endpoints[0]}, true
	}
	return target{}, false
}

func (m *monitor) manualCheck(h *hostTrust, store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { reply(w, r, code, map[string]string{"error": msg}) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "MANUAL_CHECK_ACCESS_REQUIRED")
		return
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	raw, re := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	decoded, de := contract.Decode(raw)
	var a struct {
		ConnectionID string `json:"connectionId"`
		ETag         string `json:"etag"`
		Confirm      string `json:"confirm"`
	}
	keys, ok := decoded.(map[string]any)
	if e != nil || media != "application/json" || re != nil || de != nil || !ok || len(keys) != 3 || keys["connectionId"] == nil || keys["etag"] == nil || keys["confirm"] == nil || strictJSON(bytes.NewReader(raw), &a) != nil || !rfsID.MatchString(a.ConnectionID) || a.Confirm != a.ConnectionID || a.ETag == "" {
		fail(400, "MANUAL_CHECK_INVALID_REQUEST")
		return
	}
	if !manualCheckMu.TryLock() {
		fail(429, "MANUAL_CHECK_BUSY")
		return
	}
	defer manualCheckMu.Unlock()
	state, e := store.Get()
	if e != nil || state.Current.ETag != a.ETag {
		fail(409, "CATALOG_CHANGED")
		return
	}
	t, ok := manualTarget(state, a.ConnectionID)
	if !ok {
		fail(409, "CONNECTION_DISABLED_OR_UNSUPPORTED")
		return
	}
	var out manualResult
	if t.C.Protocol == "ssh" {
		b, _, _ := sshConnectionBinding(state, a.ConnectionID)
		if !h.mu.TryLock() {
			fail(429, "SSH_TRUST_BUSY")
			return
		}
		defer h.mu.Unlock()
		if !vaultMu.TryLock() {
			fail(429, "SSH_CREDENTIAL_BUSY")
			return
		}
		defer vaultMu.Unlock()
		in, problem := sshCheckSnapshot(h, m.credentials, b)
		if problem != "" {
			out = initialSSHResult(in)
			out.Error = problem
		} else {
			out = isolatedSSHCheck(r.Context(), in)
		}
	} else {
		s := m.probe(r.Context(), t)
		out = manualResult{Status: s.Status, At: s.At, LatencyMs: s.LatencyMs, HTTPStatus: s.HTTPStatus, Error: s.Error}
	}
	latest, e := store.Get()
	if e != nil || latest.Current.ETag != a.ETag || r.Context().Err() != nil {
		fail(409, "CATALOG_CHANGED_OR_CANCELLED")
		return
	}
	// Only fixed codes leave this API. Existing probe errors are fixed codes.
	if strings.ContainsAny(out.Error, "\r\n") {
		out.Error = "CHECK_FAILED"
	}
	reply(w, r, 200, out)
}

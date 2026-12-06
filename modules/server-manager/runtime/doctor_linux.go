package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"github.com/Fifth-Ace/routerforge/internal/platform/netdoctor"
	"github.com/Fifth-Ace/routerforge/internal/safety"
	"golang.org/x/crypto/ssh"
)

const doctorConfigPath = "/opt/etc/routerforge/network-doctor-v1.json"
const doctorTargetLimit = 16
const doctorObserverLimit = 3 // plus the local router
const doctorHistoryLimit = 20
const doctorBodyLimit = 64 << 10
const doctorLocal = "local"

//go:embed doctor_remote.py
var doctorRemoteSource string

type doctorSpec = netdoctor.Spec

type doctorObserver struct {
	ConnectionID  string `json:"connectionId"`
	LocationLabel string `json:"locationLabel"`
}
type doctorConfig struct {
	SchemaVersion int              `json:"schemaVersion"`
	LocalLabel    string           `json:"localLabel"`
	Targets       []doctorSpec     `json:"targets"`
	Observers     []doctorObserver `json:"observers"`
	Automatic     bool             `json:"automatic"`
	Notify        bool             `json:"notify,omitempty"`
	IntervalSec   int              `json:"intervalSec"`
}

// CheckRequest is normalized from an explicitly saved target, not a remote command.
type doctorRequest = netdoctor.Request
type doctorWire = netdoctor.Result

type doctorResult struct {
	doctorWire
	ObserverID    string `json:"observerId"`
	LocationLabel string `json:"locationLabel"`
	RoundID       string `json:"roundId"`
}
type doctorCell struct {
	TargetID   string         `json:"targetId"`
	ObserverID string         `json:"observerId"`
	History    []doctorResult `json:"history"`
}
type doctorState struct {
	quick *doctorQuick

	mu              sync.Mutex
	path            string
	trust           *hostTrust
	cfg             doctorConfig
	targets         []doctorRequest
	configError     string
	revision        uint64
	running, queued bool
	cancel          context.CancelFunc
	roundID         string
	next            time.Time
	completedAt     time.Time
	progress, total int
	cells           map[string]doctorCell
	catalogueETag   string
}

func defaultDoctorConfig() doctorConfig {
	return doctorConfig{SchemaVersion: 1, LocalLabel: "RouterForge", Targets: []doctorSpec{}, Observers: []doctorObserver{}, IntervalSec: 3600}
}
func doctorLabel(s string, max int) bool { return netdoctor.Label(s, max) }
func normalizeDoctorTarget(s doctorSpec) (doctorRequest, error) {
	return netdoctor.Normalize(s)
}
func validateDoctorConfig(c doctorConfig) (doctorConfig, []doctorRequest, error) {
	if c.SchemaVersion != 1 || !doctorLabel(c.LocalLabel, 100) || c.IntervalSec < 300 || c.IntervalSec > 86400 || len(c.Targets) > doctorTargetLimit || len(c.Observers) > doctorObserverLimit {
		return c, nil, errors.New("INVALID_DOCTOR_CONFIG")
	}
	c.Targets = append([]doctorSpec{}, c.Targets...)
	c.Observers = append([]doctorObserver{}, c.Observers...)
	ts := make([]doctorRequest, 0, len(c.Targets))
	seen := map[string]bool{}
	for i, s := range c.Targets {
		t, e := normalizeDoctorTarget(s)
		if e != nil {
			return c, nil, fmt.Errorf("TARGET_%d: %s", i+1, e)
		}
		if seen[t.ID] {
			return c, nil, fmt.Errorf("DUPLICATE_TARGET_%d", i+1)
		}
		seen[t.ID] = true
		c.Targets[i] = doctorSpec{Spec: t.Spec, Group: t.Group}
		ts = append(ts, t)
	}
	seen = map[string]bool{}
	for _, o := range c.Observers {
		if !rfsID.MatchString(o.ConnectionID) || !doctorLabel(o.LocationLabel, 100) || seen[o.ConnectionID] {
			return c, nil, errors.New("INVALID_OBSERVER")
		}
		seen[o.ConnectionID] = true
	}
	return c, ts, nil
}
func newDoctor(path string, h *hostTrust) *doctorState {
	d := &doctorState{path: path, trust: h, cfg: defaultDoctorConfig(), targets: []doctorRequest{}, cells: map[string]doctorCell{}, revision: 1}
	raw, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return d
	}
	var c doctorConfig
	if e != nil || len(raw) > doctorBodyLimit || strictJSON(bytes.NewReader(raw), &c) != nil {
		d.configError = "CONFIG_UNAVAILABLE"
		return d
	}
	c, ts, e := validateDoctorConfig(c)
	if e != nil {
		d.configError = "CONFIG_INVALID"
		return d
	}
	if raw, err := os.ReadFile(path + ".notify"); err == nil {
		c.Notify = strings.TrimSpace(string(raw)) == "true"
	}
	d.cfg, d.targets = c, ts
	return d
}
func (d *doctorState) view(store catalogueReader) map[string]any {
	current, err := store.Get()
	d.mu.Lock()
	defer d.mu.Unlock()
	cells := make([]doctorCell, 0, len(d.cells))
	for _, c := range d.cells {
		if c.ObserverID != doctorLocal && (err != nil || current.Current.ETag != d.catalogueETag) {
			continue
		}
		c.History = append([]doctorResult{}, c.History...)
		cells = append(cells, c)
	}
	return map[string]any{"config": d.cfg, "targets": d.targets, "revision": d.revision, "running": d.running, "queued": d.queued, "roundId": d.roundID, "completedAt": d.completedAt, "catalogueETag": d.catalogueETag, "progress": d.progress, "total": d.total, "nextAt": d.next, "cells": cells, "configError": d.configError, "pollingEnabled": pollingEnabled(), "historyLimit": doctorHistoryLimit, "quick": d.quickViewLocked(current.Current.ETag, err == nil)}
}
func (d *doctorState) action(store catalogueReader, w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { reply(w, r, code, map[string]string{"error": msg}) }
	if r.Header.Get("X-RouterForge-Module-Authorized") != "core-authorized-v1" {
		fail(403, "DOCTOR_ROOT_SESSION_REQUIRED")
		return
	}
	var a struct {
		Action   string        `json:"action"`
		Revision uint64        `json:"revision"`
		Config   *doctorConfig `json:"config,omitempty"`
	}
	if strictJSON(http.MaxBytesReader(w, r.Body, doctorBodyLimit), &a) != nil {
		fail(400, "INVALID_DOCTOR_REQUEST")
		return
	}
	if a.Action == "view" && a.Config == nil {
		reply(w, r, 200, d.view(store))
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if a.Revision != d.revision {
		fail(409, "DOCTOR_CONFIG_CHANGED")
		return
	}
	switch a.Action {
	case "quick":
		if a.Config == nil {
			fail(400, "CONFIG_REQUIRED")
			return
		}
		if d.running || d.queued || d.quickBusyLocked() {
			fail(409, "DOCTOR_BUSY")
			return
		}
		q, e := newDoctorQuick(store, *a.Config)
		if e != nil {
			fail(400, e.Error())
			return
		}
		d.quick = q
	case "quick-stop":
		if a.Config != nil {
			fail(400, "INVALID_DOCTOR_REQUEST")
			return
		}
		if d.quick != nil && d.quickBusyLocked() {
			if d.quick.cancel != nil {
				d.quick.cancel()
			} else {
				d.quick.State = "stopped"
			}
		}
	case "save":
		if a.Config == nil {
			fail(400, "CONFIG_REQUIRED")
			return
		}
		c, ts, e := validateDoctorConfig(*a.Config)
		if e != nil {
			fail(400, e.Error())
			return
		}
		if len(c.Observers) > 0 {
			s, e := store.Get()
			if e != nil {
				fail(503, "CATALOG_UNAVAILABLE")
				return
			}
			for _, o := range c.Observers {
				t, ok := manualTarget(s, o.ConnectionID)
				if !ok || t.C.Protocol != "ssh" {
					fail(400, "OBSERVER_SSH_CONNECTION_REQUIRED")
					return
				}
			}
		}
		disk := c
		disk.Notify = false
		raw, e := json.Marshal(disk)
		if e != nil || safety.WriteFileAtomic(d.path, append(raw, '\n'), 0600) != nil {
			fail(500, "DOCTOR_CONFIG_WRITE_FAILED")
			return
		}
		if d.cancel != nil {
			d.cancel()
		}
		before, _ := json.Marshal(struct {
			Local     string
			Targets   []doctorSpec
			Observers []doctorObserver
		}{d.cfg.LocalLabel, d.cfg.Targets, d.cfg.Observers})
		after, _ := json.Marshal(struct {
			Local     string
			Targets   []doctorSpec
			Observers []doctorObserver
		}{c.LocalLabel, c.Targets, c.Observers})
		// Notification preference is independent of the legacy target catalogue.
		if c.Notify != d.cfg.Notify {
			if e := safety.WriteFileAtomic(d.path+".notify", []byte(strconv.FormatBool(c.Notify)+"\n"), 0600); e != nil {
				c.Notify = d.cfg.Notify
				d.cfg, d.targets = c, ts
				d.revision++
				d.queued = false
				d.cells = map[string]doctorCell{}
				d.roundID = ""
				d.completedAt = time.Time{}
				d.progress, d.total = 0, 0
				d.configError = ""
				d.next = time.Now().Add(time.Duration(c.IntervalSec) * time.Second)
				fail(500, "DOCTOR_NOTIFICATION_SAVE_FAILED")
				return
			}
		}
		d.cfg, d.targets = c, ts
		d.configError = ""
		d.revision++
		d.queued = false
		if !bytes.Equal(before, after) {
			d.cells = map[string]doctorCell{}
			d.roundID = ""
			d.completedAt = time.Time{}
			d.progress = 0
			d.total = 0
		}
		d.next = time.Now().Add(time.Duration(c.IntervalSec) * time.Second)
	case "run":
		if a.Config != nil || len(d.targets) == 0 || d.configError != "" {
			fail(400, "DOCTOR_TARGETS_REQUIRED")
			return
		}
		if d.running || d.queued || d.quickBusyLocked() {
			fail(409, "DOCTOR_BUSY")
			return
		}
		d.queued = true
	case "stop":
		if a.Config != nil {
			fail(400, "INVALID_DOCTOR_REQUEST")
			return
		}
		d.queued = false
		if d.cancel != nil {
			d.cancel()
		}
		d.next = time.Now().Add(time.Duration(d.cfg.IntervalSec) * time.Second)
	default:
		fail(400, "INVALID_DOCTOR_ACTION")
		return
	}
	reply(w, r, 200, map[string]any{"ok": true, "revision": d.revision})
}
func (d *doctorState) tick(ctx context.Context, m *monitor, store catalogueReader, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.quickBusyLocked() {
		if !d.running && d.quick.State == "queued" {
			q := d.quick
			child, cancel := context.WithCancel(ctx)
			q.cancel = cancel
			q.State = "running"
			go d.runQuick(child, m, store, q)
		}
		return
	}
	if d.running || len(d.targets) == 0 || d.configError != "" || (!d.queued && !(d.cfg.Automatic && pollingEnabled() && !now.Before(d.next))) {
		return
	}
	child, cancel := context.WithCancel(ctx)
	d.cancel = cancel
	d.running = true
	d.queued = false
	d.progress = 0
	d.total = len(d.targets) * (1 + len(d.cfg.Observers))
	d.roundID = now.UTC().Format(time.RFC3339Nano)
	d.completedAt = time.Time{}
	go d.run(child, m, store, d.cfg, append([]doctorRequest{}, d.targets...), d.revision, d.roundID)
}
func (d *doctorState) append(rev uint64, round string, observer doctorObserver, w doctorWire) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if rev != d.revision || round != d.roundID {
		return
	}
	key := w.TargetID + "/" + observer.ConnectionID
	c := d.cells[key]
	c.TargetID = w.TargetID
	c.ObserverID = observer.ConnectionID
	c.History = append(c.History, doctorResult{w, observer.ConnectionID, observer.LocationLabel, round})
	if len(c.History) > doctorHistoryLimit {
		c.History = append([]doctorResult{}, c.History[len(c.History)-doctorHistoryLimit:]...)
	}
	d.cells[key] = c
	d.progress++
}
func (d *doctorState) run(ctx context.Context, m *monitor, store catalogueReader, c doctorConfig, ts []doctorRequest, rev uint64, round string) {
	defer func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if ctx.Err() == nil && d.revision == rev && d.roundID == round && d.progress == d.total {
			d.completedAt = time.Now().UTC()
		}
		if d.cancel != nil {
			d.cancel()
		}
		d.cancel = nil
		d.running = false
		if d.revision == rev {
			d.next = time.Now().Add(time.Duration(c.IntervalSec) * time.Second)
		}
	}()
	s, e := store.Get()
	// Existing catalogue revision is the boundary for remote observer evidence.
	if e == nil {
		d.mu.Lock()
		if rev == d.revision && d.catalogueETag != s.Current.ETag {
			for key, cell := range d.cells {
				if cell.ObserverID != doctorLocal {
					delete(d.cells, key)
				}
			}
			d.catalogueETag = s.Current.ETag
		}
		d.mu.Unlock()
	}
	for _, t := range ts {
		if ctx.Err() != nil {
			return
		}
		v := runDoctorLocal(ctx, t)
		if ctx.Err() == nil {
			d.append(rev, round, doctorObserver{doctorLocal, c.LocalLabel}, v)
		}
	}
	for _, o := range c.Observers {
		if ctx.Err() != nil {
			return
		}
		var rows map[string]doctorWire
		code := "CATALOG_UNAVAILABLE"
		if e == nil {
			rows, code = m.runDoctorRemote(ctx, d.trust, store, s, o, ts)
		}
		if ctx.Err() != nil {
			return
		}
		if code == "" {
			code = "OBSERVER_RESPONSE_MISSING"
		}
		for _, t := range ts {
			v, ok := rows[t.ID]
			if !ok {
				v = doctorObserverError(t, code)
			}
			d.append(rev, round, o, v)
		}
	}
}
func doctorObserverError(t doctorRequest, code string) doctorWire {
	now := time.Now().UTC()
	return doctorWire{TargetID: t.ID, Protocol: t.Protocol, StartedAt: now, FinishedAt: now, Status: "observer-error", ErrorCode: code}
}
func runDoctorLocal(parent context.Context, t doctorRequest) doctorWire {
	return netdoctor.Probe(parent, t)
}

// This helper shares the established SSH binding, credential vault and pinned key.
// A fixed bundled Python observer is sent over SSH; target data is JSON on stdin.
// No new server listener, files, packages or public RPC endpoints are needed.
type doctorSSHInput struct {
	SSH     sshCheckInput   `json:"ssh"`
	Targets []doctorRequest `json:"targets"`
}
type doctorSSHOutput struct {
	Rows      []doctorWire `json:"rows"`
	ErrorCode string       `json:"errorCode"`
}

func (m *monitor) runDoctorRemote(ctx context.Context, h *hostTrust, store catalogueReader, s contract.State, o doctorObserver, ts []doctorRequest) (map[string]doctorWire, string) {
	current, e := store.Get()
	if e != nil || current.Current.ETag != s.Current.ETag {
		return nil, "CATALOG_CHANGED"
	}
	b, enabled, ok := sshConnectionBinding(current, o.ConnectionID)
	if !ok || !enabled {
		return nil, "OBSERVER_DISABLED"
	}
	t, ok := manualTarget(current, o.ConnectionID)
	if !ok || t.C.Protocol != "ssh" {
		return nil, "OBSERVER_DISABLED"
	}
	if !h.mu.TryLock() {
		return nil, "SSH_TRUST_BUSY"
	}
	if !vaultMu.TryLock() {
		h.mu.Unlock()
		return nil, "SSH_CREDENTIAL_BUSY"
	}
	in, problem := sshCheckSnapshot(h, m.credentials, b)
	seal, se := m.sealTerminal(h, o.ConnectionID)
	vaultMu.Unlock()
	h.mu.Unlock()
	if problem != "" || se != nil || in.Trust != "trusted" || in.Profile == nil || in.Credentials != "stored" {
		return nil, "SSH_TRUST_AND_PROFILE_REQUIRED"
	}
	raw, e := json.Marshal(doctorSSHInput{SSH: in, Targets: ts})
	if e != nil {
		return nil, "OBSERVER_WORKER_FAILED"
	}
	defer clear(raw)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(20+7*len(ts))*time.Second)
	defer cancel()
	exe, e := os.Executable()
	if e != nil {
		return nil, "OBSERVER_WORKER_FAILED"
	}
	cmd, e := safety.CommandContext(ctx, exe, "--doctor-helper")
	if e != nil {
		return nil, "OBSERVER_WORKER_FAILED"
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=64MiB")
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stderr = io.Discard
	out, e := cmd.Output()
	if e != nil || len(out) > proxyRPCResponseLimit {
		return nil, "OBSERVER_SSH_FAILED"
	}
	latest, e := store.Get()
	if e != nil || latest.Current.ETag != current.Current.ETag {
		return nil, "CATALOG_CHANGED"
	}
	latestSeal, e := m.sealTerminal(h, o.ConnectionID)
	if e != nil || latestSeal != seal {
		return nil, "SSH_BINDING_CHANGED"
	}
	var response doctorSSHOutput
	if strictJSON(bytes.NewReader(out), &response) != nil || len(response.Rows) > len(ts) {
		return nil, "OBSERVER_INVALID_RESPONSE"
	}
	rows := map[string]doctorWire{}
	for _, v := range response.Rows {
		for _, t := range ts {
			if validDoctorWire(v, t) {
				if _, exists := rows[t.ID]; exists {
					return nil, "OBSERVER_INVALID_RESPONSE"
				}
				rows[t.ID] = v
				break
			}
		}
	}
	return rows, response.ErrorCode
}
func validDoctorWire(v doctorWire, t doctorRequest) bool {
	if v.TargetID != t.ID || v.Protocol != t.Protocol || v.LatencyMs == nil || *v.LatencyMs < 0 || *v.LatencyMs > 15000 || v.StartedAt.IsZero() || v.FinishedAt.Before(v.StartedAt) || len(v.DNSAnswers) > 16 {
		return false
	}
	switch v.Status {
	case "up", "down", "http-error", "unsupported":
	default:
		return false
	}
	switch v.ErrorCode {
	case "", "NETWORK_FAILED", "DNS_EMPTY", "DNS_FAILED", "ADDRESS_BLOCKED", "PING_UNAVAILABLE", "ICMP_FAILED", "TLS_CERTIFICATE", "TLS_FAILED", "TIMEOUT", "TCP_REFUSED", "INVALID_TARGET", "HTTP_STATUS":
	default:
		return false
	}
	if (v.Status == "up") != (v.ErrorCode == "") {
		return false
	}
	if t.Protocol == "http" || t.Protocol == "https" {
		if v.HTTPStatus != 0 && (v.HTTPStatus < 100 || v.HTTPStatus > 599) {
			return false
		}
		if v.Status == "up" && (v.HTTPStatus < 200 || v.HTTPStatus >= 400) {
			return false
		}
	} else if v.HTTPStatus != 0 {
		return false
	}
	if t.Protocol != "dns" && len(v.DNSAnswers) > 0 {
		return false
	}
	for _, a := range v.DNSAnswers {
		if _, e := netip.ParseAddr(a); e != nil {
			return false
		}
	}
	return true
}
func localDoctorHelper() error {
	if os.Geteuid() != 0 {
		return errSSHCredential
	}
	raw, e := io.ReadAll(io.LimitReader(os.Stdin, sshCredentialBodyLimit+doctorBodyLimit+1))
	if e != nil || len(raw) > sshCredentialBodyLimit+doctorBodyLimit {
		return errSSHCredential
	}
	defer clear(raw)
	var in doctorSSHInput
	if strictJSON(bytes.NewReader(raw), &in) != nil || !validHostBinding(in.SSH.Binding) || in.SSH.Trust != "trusted" || in.SSH.Credentials != "stored" || in.SSH.Profile == nil || !validSSHProfile(*in.SSH.Profile) || len(in.Targets) < 1 || len(in.Targets) > doctorTargetLimit {
		return errSSHCredential
	}
	for _, t := range in.Targets {
		n, e := normalizeDoctorTarget(doctorSpec{Spec: t.Spec, Group: t.Group})
		if e != nil || n != t {
			return errors.New("INVALID_TARGET")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(18+7*len(in.Targets))*time.Second)
	defer cancel()
	response := runDoctorSSH(ctx, in)
	return json.NewEncoder(os.Stdout).Encode(response)
}
func runDoctorSSH(ctx context.Context, in doctorSSHInput) (out doctorSSHOutput) {
	out.ErrorCode = "OBSERVER_SSH_FAILED"
	out.Rows = []doctorWire{}
	key, e := parseTrustKey(in.SSH.Key)
	if e != nil {
		out.ErrorCode = "SSH_TRUST_REQUIRED"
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
			out.ErrorCode = "SSH_PRIVATE_KEY_INVALID"
			return
		}
		auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	}
	dialCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	ip, e := resolve(dialCtx, in.SSH.Binding.Host)
	if e != nil {
		out.ErrorCode = "OBSERVER_RESOLVE_FAILED"
		return
	}
	conn, e := (&net.Dialer{}).DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(in.SSH.Binding.Port)))
	if e != nil {
		out.ErrorCode = "OBSERVER_TCP_FAILED"
		return
	}
	defer conn.Close()
	stop()
	cancelConn := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer cancelConn()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	cfg := &ssh.ClientConfig{User: p.Username, Auth: auth, HostKeyAlgorithms: append([]string(nil), sshHostAlgorithms...), HostKeyCallback: ssh.FixedHostKey(key)}
	sc, ch, req, e := ssh.NewClientConn(conn, net.JoinHostPort(in.SSH.Binding.Host, strconv.Itoa(in.SSH.Binding.Port)), cfg)
	if e != nil {
		return
	}
	client := ssh.NewClient(sc, ch, req)
	defer client.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	sess, e := client.NewSession()
	if e != nil {
		return
	}
	defer sess.Close()
	raw, e := json.Marshal(in.Targets)
	if e != nil {
		return
	}
	sess.Stdin = bytes.NewReader(raw)
	var buf proxyRPCBuffer
	sess.Stdout = &buf
	sess.Stderr = io.Discard
	command := "python3 -B -c '" + strings.ReplaceAll(doctorRemoteSource, "'", "'\"'\"'") + "'"
	e = sess.Run(command)
	if buf.overflow {
		out.ErrorCode = "OBSERVER_RESPONSE_LIMIT"
		return
	}
	if e == nil {
		out.ErrorCode = ""
	} else {
		out.ErrorCode = "OBSERVER_REMOTE_CHECK_FAILED"
	}
	for _, line := range bytes.Split(bytes.TrimSpace(buf.buf.Bytes()), []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var v doctorWire
		if strictJSON(bytes.NewReader(line), &v) != nil {
			out.ErrorCode = "OBSERVER_INVALID_RESPONSE"
			out.Rows = nil
			return
		}
		out.Rows = append(out.Rows, v)
	}
	return
}

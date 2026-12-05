package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const incidentHistoryPath = "/opt/etc/routerforge/incident-history.json"
const incidentHistoryLimit = 512 << 10
const incidentHistoryInterval = 60 * time.Second

var incidentHistoryID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var coreIncidentLinks = platformevents.NewIncidentLinks()
var coreIncidentHistory = &incidentHistory{status: "not-started"}

type incidentHistoryFile struct {
	Schema int                    `json:"schema_version"`
	Events []platformevents.Event `json:"events"`
}
type incidentHistory struct {
	mu        sync.Mutex
	status    string
	lastSaved time.Time
	digest    [32]byte
	started   bool
}

func (h *incidentHistory) state() (string, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.status, h.lastSaved
}
func historyComponent(c string) bool {
	switch c {
	case "tls", "core", "cpu", "ram", "storage", "thermal", "network", "watchdog", "admin-service", "policy", "dns", "dns-router", "dns-router-lite", "admin", "monitoring", "network-tools", "nfqws-manager", "profiling", "antiscan-manager", "crowdsec-manager", "port-access-manager":
		return true
	}
	return false
}
func historyType(t string) bool {
	switch t {
	case "network-doctor.divergence", "network-doctor.recovered", "tls.problem", "tls.changed", "tls.key-changed", "tls.recovered", "automation.restart-verified", "automation.restart-rejected", "automation.restart-unverified", "automation.notification", "core.ready", "module.health.up", "module.health.down", "module.health.escalated", "module.health.recovered", "device.network.down", "device.network.missing", "device.network.recovered", "device.storage.warning", "device.storage.critical", "device.storage.recovered", "device.thermal.warning", "device.thermal.critical", "device.thermal.recovered", "device.watchdog.failed", "device.watchdog.recovered", "service.action.rejected", "service.action.failed", "service.action.committed", "transaction.committed", "transaction.failed", "transaction.ambiguous", "transaction.rolled_back", "alert.opened", "alert.severity_changed", "alert.acknowledged", "alert.resolved", "alert.retired", "dns.upstream.down", "dns.upstream.pin-mismatch", "dns.upstream.severity_changed", "dns.upstream.recovered", "dns.upstream.retired":
		return true
	}
	return false
}
func safeHistoryObject(s string) string {
	if s == "" {
		return ""
	}
	d := sha256.Sum256([]byte(s))
	return "ref-" + hex.EncodeToString(d[:12])
}
func historyMetadata(e platformevents.Event) (platformevents.Event, bool) {
	if !incidentHistoryID.MatchString(e.ID) || e.Time.IsZero() || !historyComponent(e.Component) || !historyType(e.Type) || (e.Severity != platformevents.Info && e.Severity != platformevents.Warning && e.Severity != platformevents.Critical) {
		return platformevents.Event{}, false
	}
	if e.IncidentID != "" && !incidentHistoryID.MatchString(e.IncidentID) {
		return platformevents.Event{}, false
	}
	// Never persist raw messages, payloads, paths, hostnames or transaction secrets.
	// Restored records are explicitly marked; preserve existing pseudonyms.
	obj := safeHistoryObject(e.ObjectID)
	tx := safeHistoryObject(e.TransactionID)
	if e.Message == e.Type && len(e.Context) == 1 && e.Context["archived_metadata"] == true {
		if e.ObjectID == "" || historyRef.MatchString(e.ObjectID) {
			obj = e.ObjectID
		}
		if e.TransactionID == "" || historyRef.MatchString(e.TransactionID) {
			tx = e.TransactionID
		}
	}
	return platformevents.Event{ID: e.ID, Time: e.Time.UTC(), Component: e.Component, Severity: e.Severity, Type: e.Type, Message: e.Type, ObjectID: obj, TransactionID: tx, IncidentID: e.IncidentID, Recovery: e.Recovery, Context: map[string]any{"archived_metadata": true}}, true
}
func historyEncode(r *platformevents.Ring) ([]byte, error) {
	rows := []platformevents.Event{}
	for _, e := range r.Snapshot(0) {
		if v, ok := historyMetadata(e); ok {
			rows = append(rows, v)
		}
	}
	b, err := json.Marshal(incidentHistoryFile{1, rows})
	if err != nil || len(b) > incidentHistoryLimit {
		return nil, errors.New("history limit")
	}
	return b, nil
}

var historyRef = regexp.MustCompile(`^ref-[0-9a-f]{24}$`)

func historyDecode(data []byte, capacity int) ([]platformevents.Event, error) {
	if len(data) > incidentHistoryLimit {
		return nil, errors.New("history size")
	}
	var v incidentHistoryFile
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || v.Schema != 1 || len(v.Events) > capacity {
		return nil, errors.New("history schema")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return nil, errors.New("history trailing data")
	}
	seen := map[string]bool{}
	for _, e := range v.Events {
		if _, ok := historyMetadata(e); !ok || seen[e.ID] || e.Message != e.Type || len(e.Context) != 1 || e.Context["archived_metadata"] != true || (e.ObjectID != "" && !historyRef.MatchString(e.ObjectID)) || (e.TransactionID != "" && !historyRef.MatchString(e.TransactionID)) {
			return nil, errors.New("history record")
		}
		seen[e.ID] = true
	}
	return v.Events, nil
}
func historyPathSafe(path string) (os.FileInfo, error) {
	p, err := os.Lstat(filepath.Dir(path))
	if err != nil || !p.IsDir() || p.Mode().Perm()&0022 != 0 {
		return nil, errors.New("history directory")
	}
	s, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !s.Mode().IsRegular() || s.Mode().Perm()&0077 != 0 || s.Size() > incidentHistoryLimit {
		return nil, errors.New("history file")
	}
	return s, nil
}
func historyRead(path string, capacity int) ([]platformevents.Event, []byte, error) {
	s, err := historyPathSafe(path)
	if err != nil || s == nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(s, actual) {
		return nil, nil, errors.New("history identity")
	}
	b, err := io.ReadAll(io.LimitReader(f, incidentHistoryLimit+1))
	if err != nil {
		return nil, nil, err
	}
	rows, err := historyDecode(b, capacity)
	return rows, b, err
}
func (h *incidentHistory) init(path string, r *platformevents.Ring) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.started {
		return false
	}
	h.started = true
	rows, b, err := historyRead(path, r.Capacity())
	if err != nil {
		h.status = "unavailable"
		return false
	}
	for _, e := range rows {
		r.RestoreHistory(e)
	}
	if b != nil {
		h.digest = sha256.Sum256(b)
	}
	h.status = "ready"
	return true
}
func (h *incidentHistory) flush(path string, r *platformevents.Ring, now time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.status != "ready" {
		return errors.New("history unavailable")
	}
	b, err := historyEncode(r)
	if err == nil {
		sum := sha256.Sum256(b)
		if sum == h.digest {
			return nil
		}
		if _, err = historyPathSafe(path); err == nil {
			err = safety.WriteFileAtomic(path, b, 0600)
		}
		if err == nil {
			h.digest = sum
			h.lastSaved = now
			return nil
		}
	}
	h.status = "write-failed"
	return err
}
func startIncidentHistory() {
	ring := coreEventEngine
	if !coreIncidentHistory.init(incidentHistoryPath, ring) {
		return
	}
	go func() {
		ticker := time.NewTicker(incidentHistoryInterval)
		defer ticker.Stop()
		for now := range ticker.C {
			if coreIncidentHistory.flush(incidentHistoryPath, ring, now.UTC()) != nil {
				return
			}
		}
	}()
}

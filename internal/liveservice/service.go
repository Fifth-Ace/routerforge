package liveservice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Preferences struct {
	Enabled       bool   `json:"enabled"`
	Notifications bool   `json:"notifications"`
	Policy        string `json:"policy"`
}
type Event struct {
	ID     string    `json:"id"`
	Action string    `json:"action"`
	At     time.Time `json:"at"`
}
type diskState struct {
	Preferences Preferences       `json:"preferences"`
	Envelope    []byte            `json:"envelope"`
	Applied     map[string]string `json:"applied"`
	Dismissed   map[string]string `json:"dismissed"`
	Declined    map[string]string `json:"declined"`
	History     []Event           `json:"history"`
}
type Item struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Title     Text   `json:"title"`
	Message   Text   `json:"message"`
	Target    Target `json:"target"`
	Bytes     int    `json:"bytes"`
	Files     int    `json:"files"`
	Applied   bool   `json:"applied"`
	Dismissed bool   `json:"dismissed"`
}
type Status struct {
	Preferences         Preferences `json:"preferences"`
	Revision            uint64      `json:"revision"`
	LastSync            time.Time   `json:"last_sync"`
	Stale               bool        `json:"stale"`
	Error               string      `json:"error,omitempty"`
	Items               []Item      `json:"items"`
	History             []Event     `json:"history"`
	IntegratedCoreFixes []string    `json:"integrated_core_fixes,omitempty"`
}
type Config struct {
	PublicKey ed25519.PublicKey
	URL       string
	StatePath string
	Device    func() Device
	ReadAsset func(context.Context, string, string) ([]byte, error)
	Client    *http.Client
	Now       func() time.Time
	// Exact signed-entry identities of fixes incorporated in this running Core.
	IntegratedCoreFixes map[string]string
}
type Service struct {
	cfg                   Config
	mu                    sync.Mutex
	fetchMu               sync.Mutex
	state                 diskState
	feed                  Feed
	etag                  string
	lastAttempt, lastSync time.Time
	lastError             string
}

// NativeCoreFixes is a build-time record of explicitly integrated Core fixes.
// Add an ID and exact Entry.Identity only after its native implementation lands.
// This is not a version-order heuristic and does not attest optional modules.
func NativeCoreFixes() map[string]string {
	return map[string]string{
		// LS-02 was incorporated into the native Core UI by LS-03 (r1653).
		"RF-LS02-BELL-001": "aacf7234981be0006f5b6d06d8d0490d97eec4d5c893969ee87fa8912278a840",
	}
}

func validPolicy(p string) bool { return p == "manual" || p == "auto" || p == "notify" }
func emptyState() diskState {
	return diskState{Preferences: Preferences{true, true, "manual"}, Applied: map[string]string{}, Dismissed: map[string]string{}, Declined: map[string]string{}, History: []Event{}}
}
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	s := &Service{cfg: cfg, state: emptyState()}
	if b, err := os.ReadFile(cfg.StatePath); err == nil {
		var state diskState
		if len(b) <= 2*MaxEnvelope && decode(b, &state) == nil && validPolicy(state.Preferences.Policy) {
			if len(state.Envelope) == 0 {
				s.state = state
			} else if f, e := Verify(cfg.PublicKey, state.Envelope); e == nil {
				s.feed = f
				s.state = state
			} else {
				s.lastError = "cached feed signature invalid"
			}
		} else {
			s.lastError = "local state unreadable"
		}
	} else if !os.IsNotExist(err) {
		s.lastError = "local state unavailable"
	}
	if s.state.Applied == nil {
		s.state.Applied = map[string]string{}
	}
	if s.state.Dismissed == nil {
		s.state.Dismissed = map[string]string{}
	}
	if s.state.Declined == nil {
		s.state.Declined = map[string]string{}
	}
	return s
}
func cloneMap(m map[string]string) map[string]string {
	n := make(map[string]string, len(m))
	for k, v := range m {
		n[k] = v
	}
	return n
}
func (s *Service) clone() diskState {
	n := s.state
	n.Applied = cloneMap(n.Applied)
	n.Dismissed = cloneMap(n.Dismissed)
	n.Declined = cloneMap(n.Declined)
	n.History = append([]Event(nil), n.History...)
	return n
}
func (s *Service) save(next diskState) error {
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(b) > 2*MaxEnvelope {
		return errors.New("state size limit")
	}
	dir := filepath.Dir(s.cfg.StatePath)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".live-service-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), s.cfg.StatePath); err != nil {
		return err
	}
	s.state = next
	return nil
}
func record(n *diskState, id, action string, now time.Time) {
	n.History = append(n.History, Event{id, action, now})
	if len(n.History) > 64 {
		n.History = n.History[len(n.History)-64:]
	}
}
func lookup(f Feed, id string) (Entry, bool) {
	for _, e := range f.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}
func (s *Service) reconcile(n *diskState, f Feed, d Device) {
	for id, identity := range n.Applied {
		e, ok := lookup(f, id)
		action := ""
		switch {
		case !ok:
			action = "withdrawn"
		case e.Identity() != identity:
			action = "superseded"
		case !e.Target.Matches(d):
			action = "incompatible"
			if e.Target.Module == "core" && s.cfg.IntegratedCoreFixes[id] == identity {
				action = "integrated"
			}
		}
		if action != "" {
			delete(n.Applied, id)
			record(n, id, action, s.cfg.Now())
		}
	}
	for _, m := range []map[string]string{n.Dismissed, n.Declined} {
		for id, v := range m {
			e, ok := lookup(f, id)
			if !ok || e.Identity() != v {
				delete(m, id)
			}
		}
	}
}
func (s *Service) accept(raw []byte, f Feed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.state.Preferences.Enabled {
		return errors.New("live service disabled")
	}
	if !f.Fresh(s.cfg.Now()) {
		return errors.New("feed expired or not yet valid")
	}
	if f.Revision < s.feed.Revision {
		return errors.New("older feed rejected")
	}
	if f.Revision == s.feed.Revision {
		// The same signed payload may be reserialized by the transport.
		var old, new Envelope
		if decode(s.state.Envelope, &old) != nil || decode(raw, &new) != nil || !bytes.Equal(old.Payload, new.Payload) {
			return errors.New("feed revision reused")
		}
		return nil
	}
	n := s.clone()
	n.Envelope = append([]byte(nil), raw...)
	s.reconcile(&n, f, s.cfg.Device())
	if err := s.save(n); err != nil {
		return err
	}
	s.feed = f
	return nil
}

// Refresh is shared by the five-minute background loop and visible UI polling.
// A single request per 30 seconds; concurrent browsers share the same cache.
func (s *Service) Refresh(ctx context.Context) {
	if !s.fetchMu.TryLock() {
		return
	}
	defer s.fetchMu.Unlock()
	s.mu.Lock()
	now := s.cfg.Now()
	if !s.state.Preferences.Enabled || (!s.lastAttempt.IsZero() && now.Sub(s.lastAttempt) < 30*time.Second) {
		s.mu.Unlock()
		return
	}
	s.lastAttempt = now
	etag := s.etag
	s.mu.Unlock()
	err := s.fetch(ctx, etag)
	s.mu.Lock()
	if err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
		s.lastSync = s.cfg.Now()
	}
	auto := err == nil && s.state.Preferences.Enabled && s.state.Preferences.Policy == "auto"
	s.mu.Unlock()
	if auto {
		s.applyAutomatic(ctx)
	}
}
func (s *Service) fetch(ctx context.Context, etag string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-cache")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return errors.New("live feed unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		s.mu.Lock()
		fresh := s.feed.Fresh(s.cfg.Now())
		s.mu.Unlock()
		if !fresh {
			return errors.New("cached feed expired")
		}
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("live feed HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxEnvelope+1))
	if err != nil {
		return errors.New("feed download failed")
	}
	f, err := Verify(s.cfg.PublicKey, raw)
	if err != nil {
		return err
	}
	if err = s.accept(raw, f); err != nil {
		return err
	}
	s.mu.Lock()
	s.etag = resp.Header.Get("ETag")
	s.mu.Unlock()
	return nil
}
func (s *Service) Run(ctx context.Context) {
	s.Refresh(ctx)
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Refresh(ctx)
		}
	}
}
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.cfg.Device()
	// Versions can change while Core stays alive (module update). Retire stale overlays.
	n := s.clone()
	s.reconcile(&n, s.feed, d)
	if len(n.Applied) != len(s.state.Applied) {
		if err := s.save(n); err != nil {
			s.lastError = "cannot save retired patch state"
		}
	}
	r := Status{Preferences: s.state.Preferences, Revision: s.feed.Revision, LastSync: s.lastSync, Stale: !s.feed.Fresh(s.cfg.Now()) || s.lastError != "", Error: s.lastError, Items: []Item{}, History: append([]Event{}, s.state.History...)}
	for id := range s.cfg.IntegratedCoreFixes {
		r.IntegratedCoreFixes = append(r.IntegratedCoreFixes, id)
	}
	sort.Strings(r.IntegratedCoreFixes)
	for _, e := range s.feed.Entries {
		if !e.Target.Matches(d) {
			continue
		}
		i := Item{ID: e.ID, Type: e.Type, Title: e.Title, Message: e.Message, Target: e.Target, Files: len(e.Assets), Applied: s.state.Applied[e.ID] == e.Identity(), Dismissed: s.state.Dismissed[e.ID] == e.Identity()}
		for _, a := range e.Assets {
			i.Bytes += len(a.Content)
		}
		r.Items = append(r.Items, i)
	}
	return r
}
func (s *Service) SetPreferences(p Preferences) error {
	if !validPolicy(p.Policy) {
		return errors.New("invalid update policy")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.clone()
	n.Preferences = p
	return s.save(n)
}
func (s *Service) Dismiss(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := lookup(s.feed, id)
	if !ok {
		return errors.New("unknown notification")
	}
	n := s.clone()
	n.Dismissed[id] = e.Identity()
	return s.save(n)
}
func (s *Service) Rollback(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	identity, ok := s.state.Applied[id]
	if !ok {
		return errors.New("patch not installed")
	}
	n := s.clone()
	delete(n.Applied, id)
	n.Declined[id] = identity
	record(&n, id, "rolled_back", s.cfg.Now())
	return s.save(n)
}
func (s *Service) Apply(ctx context.Context, id string) error { return s.apply(ctx, id, false) }
func (s *Service) apply(ctx context.Context, id string, automatic bool) error {
	s.mu.Lock()
	e, ok := lookup(s.feed, id)
	identity := e.Identity()
	d := s.cfg.Device()
	if !ok || e.Type != "HOTFIX" || !s.state.Preferences.Enabled || s.state.Preferences.Policy == "notify" || !s.feed.Fresh(s.cfg.Now()) || !e.Target.Matches(d) {
		s.mu.Unlock()
		return errors.New("patch unavailable for this device")
	}
	if s.state.Applied[id] == identity {
		s.mu.Unlock()
		return nil
	}
	if automatic && (s.state.Preferences.Policy != "auto" || s.state.Declined[id] == identity) {
		s.mu.Unlock()
		return errors.New("automatic apply not enabled")
	}
	s.mu.Unlock()
	// Preflight only the files in this patch; no shell, package mutation, or full module build.
	for _, a := range e.Assets {
		b, err := s.cfg.ReadAsset(ctx, e.Target.Module, a.Path)
		if err != nil || len(b) > MaxOriginal || Digest(b) != a.OriginalSHA256 {
			return fmt.Errorf("base asset does not match: %s", a.Path)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := lookup(s.feed, id)
	if !ok || current.Identity() != identity || !s.feed.Fresh(s.cfg.Now()) || !s.state.Preferences.Enabled || s.state.Preferences.Policy == "notify" || !e.Target.Matches(s.cfg.Device()) || (automatic && (s.state.Preferences.Policy != "auto" || s.state.Declined[id] == identity)) {
		return errors.New("patch selection changed")
	}
	if s.state.Applied[id] == identity {
		return nil
	}
	for other, fingerprint := range s.state.Applied {
		p, ok := lookup(s.feed, other)
		if !ok || other == id || p.Identity() != fingerprint || p.Target.Module != e.Target.Module {
			continue
		}
		for _, a := range p.Assets {
			for _, b := range e.Assets {
				if a.Path == b.Path {
					return errors.New("another patch already changes this asset")
				}
			}
		}
	}
	n := s.clone()
	n.Applied[id] = identity
	delete(n.Declined, id)
	delete(n.Dismissed, id)
	record(&n, id, "applied", s.cfg.Now())
	return s.save(n)
}
func (s *Service) applyAutomatic(ctx context.Context) {
	status := s.Status()
	for _, i := range status.Items {
		if i.Type == "HOTFIX" && !i.Applied {
			if err := s.apply(ctx, i.ID, true); err != nil { /* Manual UI can report base mismatch; do not loop or mutate policy. */
			}
		}
	}
}

// Candidate never returns executable shell or arbitrary paths. It is only consulted
// for static JS/CSS responses. Applied fixes remain active offline until withdrawn,
// explicitly rolled back, or the exact installed version changes.
func (s *Service) Candidate(module, p string) (Asset, bool) {
	if !AssetPath(module, p) {
		return Asset{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.state.Applied) == 0 {
		return Asset{}, false
	}
	for _, e := range s.feed.Entries {
		if e.Target.Module != module || s.state.Applied[e.ID] != e.Identity() {
			continue
		}
		for _, a := range e.Assets {
			if a.Path == p && e.Target.Matches(s.cfg.Device()) {
				return a, true
			}
		}
	}
	return Asset{}, false
}
func (a Asset) Replacement(original []byte) ([]byte, bool) {
	if len(original) > MaxOriginal || Digest(original) != a.OriginalSHA256 {
		return nil, false
	}
	return a.Content, true
}

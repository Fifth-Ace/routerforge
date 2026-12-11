package dnsrouter

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"
)

// A revision describes effective rules, not downloaded source bytes, timestamps,
// memory consumption or whether this configuration is applied. Order is irrelevant.
type F10ListEvidence struct {
	Version      string `json:"version_sha256"`
	EncodedBytes int    `json:"encoded_rule_bytes"`
	Overlap      int    `json:"overlap_rules"`
	Equivalent   int    `json:"equivalent_rules"`
}

type f10RuleKey struct {
	Domain   string
	Match    string
	Upstream string
	Group    string
	Priority int
}

func f10Key(r Rule) f10RuleKey {
	return f10RuleKey{Domain: r.Domain, Match: r.Match, Upstream: r.Upstream, Group: r.GroupID, Priority: r.Priority}
}
func f10Keys(c Config, id string) map[f10RuleKey]struct{} {
	out := make(map[f10RuleKey]struct{})
	for _, r := range c.Rules {
		if r.ListID == id {
			out[f10Key(r)] = struct{}{}
		}
	}
	return out
}
func f10ListDelta(old, next Config, id string) (added, removed int) {
	a, b := f10Keys(old, id), f10Keys(next, id)
	for k := range b {
		if _, ok := a[k]; !ok {
			added++
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			removed++
		}
	}
	return
}
func f10ListEvidence(c Config) map[string]F10ListEvidence {
	// Compare exact domain/match keys across different list owners. This is not
	// a suffix-shadowing or conflict decision; the native E09 rank still owns it.
	type matchKey struct{ domain, match string }
	type owner struct {
		first    string
		multiple bool
	}
	matches := map[matchKey]owner{}
	equivalent := map[f10RuleKey]owner{}
	byList := map[string][][32]byte{}
	out := map[string]F10ListEvidence{}
	for _, l := range c.Lists {
		byList[l.ID] = [][32]byte{}
	}
	for _, r := range c.Rules {
		if _, ok := byList[r.ListID]; !ok || r.ListID == "" {
			continue
		}
		k := matchKey{r.Domain, r.Match}
		v, ok := matches[k]
		if !ok {
			v.first = r.ListID
		}
		if v.first != r.ListID {
			v.multiple = true
		}
		matches[k] = v
		rk := f10Key(r)
		e, ok := equivalent[rk]
		if !ok {
			e.first = r.ListID
		}
		if e.first != r.ListID {
			e.multiple = true
		}
		equivalent[rk] = e
		// Include ID because it is a native tie breaker. Do not include source URL.
		b, _ := json.Marshal(r)
		byList[r.ListID] = append(byList[r.ListID], sha256.Sum256(b))
		vBytes := out[r.ListID]
		vBytes.EncodedBytes += len(b)
		out[r.ListID] = vBytes
	}
	for _, r := range c.Rules {
		if _, ok := byList[r.ListID]; !ok || r.ListID == "" {
			continue
		}
		v := out[r.ListID]
		if matches[matchKey{r.Domain, r.Match}].multiple {
			v.Overlap++
		}
		if equivalent[f10Key(r)].multiple {
			v.Equivalent++
		}
		out[r.ListID] = v
	}
	for id, rows := range byList {
		sort.Slice(rows, func(i, j int) bool { return bytes.Compare(rows[i][:], rows[j][:]) < 0 })
		h := sha256.New()
		for _, row := range rows {
			_, _ = h.Write(row[:])
		}
		v := out[id]
		v.Version = hex.EncodeToString(h.Sum(nil))
		out[id] = v
	}
	return out
}

// Per-store RAM evidence. No new files or persistent config fields. UpdatedAt
// remains the durable saved-revision timestamp. Never expose URLs or raw errors.
type F10ListRefresh struct {
	ListID      string     `json:"list_id"`
	State       string     `json:"state"`
	AttemptedAt time.Time  `json:"attempted_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Added       *int       `json:"added,omitempty"`
	Removed     *int       `json:"removed,omitempty"`
	Invalid     *int       `json:"invalid,omitempty"`
	fingerprint [32]byte
}

func f10ListFingerprint(l DomainList) [32]byte {
	l.UpdatedAt = ""
	b, _ := json.Marshal(l)
	return sha256.Sum256(b)
}
func (s *ConfigStore) f10PruneRefresh(c Config) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	live := map[string][32]byte{}
	for _, l := range c.Lists {
		live[l.ID] = f10ListFingerprint(l)
	}
	for id, r := range s.refreshF10 {
		if f, ok := live[id]; !ok || f != r.fingerprint {
			delete(s.refreshF10, id)
		}
	}
}
func (s *ConfigStore) f10StartRefresh(l DomainList, at time.Time) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.refreshF10 == nil {
		s.refreshF10 = make(map[string]F10ListRefresh)
	}
	if _, ok := s.refreshF10[l.ID]; !ok && len(s.refreshF10) >= 64 {
		return
	}
	s.refreshF10[l.ID] = F10ListRefresh{ListID: l.ID, State: "RUNNING", AttemptedAt: at.UTC(), fingerprint: f10ListFingerprint(l)}
}
func (s *ConfigStore) f10FinishRefresh(l DomainList, state string, at time.Time, added, removed, invalid *int) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	r, ok := s.refreshF10[l.ID]
	if !ok || r.fingerprint != f10ListFingerprint(l) {
		return
	}
	at = at.UTC()
	r.State = state
	r.CompletedAt = &at
	r.Added = added
	r.Removed = removed
	r.Invalid = invalid
	s.refreshF10[l.ID] = r
}
func (s *ConfigStore) ListRefreshEvidenceF10(c Config) []F10ListRefresh {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	out := []F10ListRefresh{}
	for _, l := range c.Lists {
		if r, ok := s.refreshF10[l.ID]; ok && r.fingerprint == f10ListFingerprint(l) {
			out = append(out, r)
		}
	}
	return out
}

// Snapshot the last completed/ongoing attempt per list. This is historical RAM
// evidence, not proof that the list is still configured. No URL or raw error.
func (s *ConfigStore) ListRefreshEventsF10() []F10ListRefresh {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	out := make([]F10ListRefresh, 0, len(s.refreshF10))
	for _, row := range s.refreshF10 {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ListID < out[j].ListID })
	return out
}

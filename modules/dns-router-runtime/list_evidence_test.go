package dnsrouter

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestF10ListEvidence(t *testing.T) {
	a := Rule{ID: "a", Domain: "example.org", Match: "suffix", Upstream: "one", ListID: "x"}
	b := a
	b.ID = "b"
	b.ListID = "y"
	c := Config{Lists: []DomainList{{ID: "x"}, {ID: "y"}}, Rules: []Rule{a, b}}
	v := f10ListEvidence(c)
	if v["x"].Overlap != 1 || v["x"].Equivalent != 1 || len(v["x"].Version) != 64 || v["x"].EncodedBytes == 0 {
		t.Fatal(v)
	}
	c.Rules = []Rule{b, a}
	if f10ListEvidence(c)["x"] != v["x"] {
		t.Fatal("ordering changed revision")
	}
	next := c
	next.Rules = append([]Rule(nil), c.Rules...)
	next.Rules[1].Priority = 3
	if f10ListEvidence(next)["x"].Version == v["x"].Version {
		t.Fatal("priority missing from digest")
	}
	if n, d := f10ListDelta(c, next, "x"); n != 1 || d != 1 {
		t.Fatal(n, d)
	}
	if f10ListEvidence(next)["x"].Equivalent != 0 || f10ListEvidence(next)["x"].Overlap != 1 {
		t.Fatal("overlap vs equivalent")
	}
}
func TestF10RefreshEvidence(t *testing.T) {
	s := NewConfigStore("")
	other := NewConfigStore("")
	l := DomainList{ID: "x", URL: "https://example.org/private-path", Kind: "url"}
	c := Config{Lists: []DomainList{l}}
	now := time.Now()
	s.f10StartRefresh(l, now)
	zero := 0
	s.f10FinishRefresh(l, "UNCHANGED", now, &zero, &zero, nil)
	rows := s.ListRefreshEvidenceF10(c)
	if len(rows) != 1 || rows[0].State != "UNCHANGED" || rows[0].Added == nil || *rows[0].Added != 0 {
		t.Fatal(rows)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "private-path") {
		t.Fatal("URL leaked")
	}
	if len(other.ListRefreshEvidenceF10(c)) != 0 {
		t.Fatal("cross-store evidence")
	}
	changed := c
	changed.Lists = append([]DomainList(nil), c.Lists...)
	changed.Lists[0].URL = "https://example.net/list"
	if len(s.ListRefreshEvidenceF10(changed)) != 0 {
		t.Fatal("old source evidence reused")
	}
	s.f10PruneRefresh(changed)
	if len(s.ListRefreshEvidenceF10(c)) != 0 {
		t.Fatal("prune failed")
	}
}

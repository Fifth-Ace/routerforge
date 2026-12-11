package dnsrouter

import (
	"fmt"
	"strings"
	"time"
)

// Opt-in domain filtering is separate from route selection. A list reference
// reads effective rules in this revision without copying their source/ownership.
// Time-limited rules expire at lookup, without a write, scheduler or re-apply.
const F10MaxFilterEntries = 128
const F10MaxFilterDomains = MaxRules

type F10FilterConfig struct {
	Enabled bool            `json:"enabled"`
	Rules   []F10FilterRule `json:"rules"`
}
type F10FilterRule struct {
	Action    string `json:"action"`
	Domain    string `json:"domain,omitempty"`
	Match     string `json:"match,omitempty"`
	ListID    string `json:"list_id,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
}
type F10FilterDecision struct {
	Action    string `json:"action"`
	Domain    string `json:"domain,omitempty"`
	Match     string `json:"match,omitempty"`
	ListID    string `json:"list_id,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Reason    string `json:"reason"`
}
type f10FilterEntry struct {
	F10FilterRule
	expiry time.Time
}
type f10FilterIndex map[string][]f10FilterEntry

func f10ProtectedFilterDomain(name string) bool {
	return !strings.Contains(name, ".") || isProtected(name) || name == "my.keenetic.net" || strings.HasSuffix(name, ".my.keenetic.net")
}
func compileF10Filter(c Config) (f10FilterIndex, error) {
	if c.Service == nil || c.Service.DomainFilter == nil {
		return nil, nil
	}
	f := c.Service.DomainFilter
	if len(f.Rules) > F10MaxFilterEntries {
		return nil, fmt.Errorf("F10 filter exceeds %d entries", F10MaxFilterEntries)
	}
	if !f.Enabled {
		if len(f.Rules) != 0 {
			return nil, fmt.Errorf("F10 filter rules require enabled filtering")
		}
		return nil, nil
	}
	idx := make(f10FilterIndex)
	lists := make(map[string][]Rule, len(c.Lists))
	for _, l := range c.Lists {
		lists[l.ID] = nil
	}
	for _, r := range c.Rules {
		if _, ok := lists[r.ListID]; ok && r.ListID != "" {
			lists[r.ListID] = append(lists[r.ListID], r)
		}
	}
	count := 0
	seen := map[F10FilterRule]bool{}
	bindings := map[string]bool{}
	add := func(rule F10FilterRule, expiry time.Time) error {
		name, err := normalizedDomain(rule.Domain)
		if err != nil || name != rule.Domain || f10ProtectedFilterDomain(name) {
			return fmt.Errorf("F10 filter requires a public-style domain outside protected local namespaces")
		}
		if rule.Match != "exact" && rule.Match != "suffix" && rule.Match != "subdomains" {
			return fmt.Errorf("invalid F10 filter match")
		}
		if count >= F10MaxFilterDomains {
			return fmt.Errorf("F10 expanded filter exceeds %d domains", F10MaxFilterDomains)
		}
		idx[name] = append(idx[name], f10FilterEntry{F10FilterRule: rule, expiry: expiry})
		count++
		return nil
	}
	for _, r := range f.Rules {
		if r.Action != "allow" && r.Action != "block" {
			return nil, fmt.Errorf("invalid F10 filter action")
		}
		if seen[r] {
			return nil, fmt.Errorf("duplicate F10 filter entry")
		}
		seen[r] = true
		var expiry time.Time
		if r.ExpiresAt != "" {
			var err error
			expiry, err = time.Parse(time.RFC3339, r.ExpiresAt)
			if err != nil || expiry.IsZero() || len(r.ExpiresAt) > 35 {
				return nil, fmt.Errorf("invalid F10 expiry; use RFC3339 with timezone")
			}
		}
		if r.ListID != "" {
			rows, ok := lists[r.ListID]
			if !ok || r.Domain != "" || r.Match != "" || bindings[r.ListID] {
				return nil, fmt.Errorf("F10 list reference missing, duplicate or mixed with domain")
			}
			bindings[r.ListID] = true
			// A referenced empty list is allowed; it contributes no filter entries.
			for _, row := range rows {
				copy := r
				copy.Domain = row.Domain
				copy.Match = row.Match
				if err := add(copy, expiry); err != nil {
					return nil, err
				}
			}
		} else if err := add(r, expiry); err != nil {
			return nil, err
		}
	}
	return idx, nil
}

// Precedence: most specific domain, then exact > suffix > subdomains, then
// allow over block. Expiry is inclusive (expired at or after the instant).
// A positive allow is only a filtering exception, not a bypass of ACL, rate
// limits, local namespace ownership or the normal DNS routing policy.
func (e *Engine) EvaluateDomainFilterF10(raw string, now time.Time) F10FilterDecision {
	out := F10FilterDecision{Action: "allow", Reason: "disabled"}
	if e == nil || e.filterF10 == nil {
		return out
	}
	name := strings.TrimSuffix(strings.ToLower(raw), ".")
	if f10ProtectedFilterDomain(name) {
		out.Reason = "protected_local"
		return out
	}
	if _, err := normalizedDomain(name); err != nil {
		out.Reason = "unsupported_wire_name"
		return out
	}
	out.Reason = "no_match"
	for suffix := name; ; {
		best := -1
		for _, r := range e.filterF10[suffix] {
			if !r.expiry.IsZero() && !now.Before(r.expiry) {
				continue
			}
			exact := suffix == name
			rank := -1
			switch r.Match {
			case "exact":
				if exact {
					rank = 2
				}
			case "suffix":
				rank = 1
			case "subdomains":
				if !exact {
					rank = 0
				}
			}
			if rank < 0 {
				continue
			}
			if rank > best || rank == best && r.Action == "allow" && out.Action != "allow" {
				out = F10FilterDecision{Action: r.Action, Domain: r.Domain, Match: r.Match, ListID: r.ListID, ExpiresAt: r.ExpiresAt, Reason: "matched"}
				best = rank
			}
		}
		if best >= 0 {
			return out
		}
		dot := strings.IndexByte(suffix, '.')
		if dot < 0 {
			break
		}
		suffix = suffix[dot+1:]
	}
	return out
}

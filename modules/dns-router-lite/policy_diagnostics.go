package lite

import (
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
	"github.com/miekg/dns"
)

// The existing 128-entry trace includes individual upstream attempts, cache
// hits, ACL rejects and local answers. It is not a request-count history.
type F10TraceGroup struct {
	Key             string `json:"key"`
	Records         int    `json:"records"`
	Failed          int    `json:"failed"`
	Cache           int    `json:"cache"`
	FailureFallback int    `json:"failure_fallback"`
}
type F10TraceSummary struct {
	Records         int             `json:"records"`
	Failed          int             `json:"failed"`
	Cache           int             `json:"cache"`
	FailureFallback int             `json:"failure_fallback"`
	Oldest          *time.Time      `json:"oldest,omitempty"`
	Newest          *time.Time      `json:"newest,omitempty"`
	Clients         []F10TraceGroup `json:"clients"`
	Domains         []F10TraceGroup `json:"domains"`
	Upstreams       []F10TraceGroup `json:"upstreams"`
	Latest          *Trace          `json:"latest_matching_trace,omitempty"`
}

func f10GroupAdd(m map[string]F10TraceGroup, k string, t Trace) {
	if k == "" {
		k = "unknown"
	}
	v := m[k]
	v.Key = k
	v.Records++
	if !t.Success {
		v.Failed++
	}
	if t.Cache {
		v.Cache++
	}
	if t.FailureFallback {
		v.FailureFallback++
	}
	m[k] = v
}
func f10Top(m map[string]F10TraceGroup) []F10TraceGroup {
	out := make([]F10TraceGroup, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Records != out[j].Records {
			return out[i].Records > out[j].Records
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}
func f10TraceSummary(traces []Trace, name, mac, client, qtype string, now time.Time) F10TraceSummary {
	var out F10TraceSummary
	clients, domains, upstreams := map[string]F10TraceGroup{}, map[string]F10TraceGroup{}, map[string]F10TraceGroup{}
	if len(traces) > 128 {
		traces = traces[len(traces)-128:]
	}
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	for _, t := range traces {
		if t.Internal || t.Time.IsZero() || t.Time.After(now) {
			continue
		}
		out.Records++
		if !t.Success {
			out.Failed++
		}
		if t.Cache {
			out.Cache++
		}
		if t.FailureFallback {
			out.FailureFallback++
		}
		at := t.Time
		if out.Oldest == nil || at.Before(*out.Oldest) {
			out.Oldest = &at
		}
		if out.Newest == nil || at.After(*out.Newest) {
			out.Newest = &at
		}
		key := t.Client
		if t.DeviceMAC != "" {
			key = t.DeviceMAC
		}
		f10GroupAdd(clients, key, t)
		f10GroupAdd(domains, t.Name, t)
		f10GroupAdd(upstreams, t.Used, t)
		if name != "" && strings.EqualFold(t.Name, name) && (qtype == "" || t.Type == dns.StringToType[qtype]) && (mac == "" || mac == t.DeviceMAC) && (client == "" || client == t.Client) && (out.Latest == nil || !t.Time.Before(out.Latest.Time)) {
			v := t
			out.Latest = &v
		}
	}
	out.Clients = f10Top(clients)
	out.Domains = f10Top(domains)
	out.Upstreams = f10Top(upstreams)
	return out
}

// Final handler observations, separate from upstream-attempt traces. AD is
// an observed reply bit only, never a local DNSSEC validation verdict.
type F10ResponseView struct {
	Handled          uint64 `json:"handled"`
	Replies          uint64 `json:"replies"`
	NoReply          uint64 `json:"no_reply"`
	ClientDO         uint64 `json:"client_do"`
	ReplyAD          uint64 `json:"reply_ad"`
	AAAAReplies      uint64 `json:"aaaa_replies"`
	AAAAWithAnswer   uint64 `json:"aaaa_with_answer"`
	DNS64Synthesized uint64 `json:"dns64_synthesized"`
}
type f10ResponseEvidence struct {
	mu   sync.Mutex
	view F10ResponseView
}

func (s *f10ResponseEvidence) observe(q, a *dns.Msg, synthesized bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := &s.view
	v.Handled++
	if q != nil {
		if opt := q.IsEdns0(); opt != nil && opt.Do() {
			v.ClientDO++
		}
	}
	if a == nil {
		v.NoReply++
		return
	}
	v.Replies++
	if a.AuthenticatedData {
		v.ReplyAD++
	}
	if q == nil || len(q.Question) != 1 || q.Question[0].Qtype != dns.TypeAAAA {
		return
	}
	v.AAAAReplies++
	for _, rr := range a.Answer {
		if rr != nil && rr.Header().Rrtype == dns.TypeAAAA {
			v.AAAAWithAnswer++
			break
		}
	}
	if synthesized {
		v.DNS64Synthesized++
	}
}
func (s *f10ResponseEvidence) snapshot() F10ResponseView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view
}

type F10Simulation struct {
	DomainFilter      *dr.F10FilterDecision `json:"domain_filter,omitempty"`
	QType             string                `json:"qtype"`
	ACL               string                `json:"acl"`
	ACLSource         string                `json:"acl_source"`
	Local             string                `json:"local"`
	LocalRCode        *int                  `json:"local_rcode,omitempty"`
	LocalAnswerCount  *int                  `json:"local_answer_count,omitempty"`
	PolicyCache       string                `json:"policy_cache"`
	DynamicProtection string                `json:"dynamic_protection"`
	ECSMode           string                `json:"ecs_mode"`
	ReverseMode       string                `json:"reverse_mode"`
}

func f10Simulate(cfg dr.Config, compiled *dr.Engine, active *Engine, route dr.ClientDecision, domain, mac, client, qtype string) F10Simulation {
	v := F10Simulation{QType: qtype, ACL: "not_evaluated", ACLSource: "configured_networks_only", Local: "not_local", PolicyCache: "not_evaluated", DynamicProtection: "not_evaluated", ECSMode: "inherit", ReverseMode: "stock"}
	if cfg.Service == nil {
		v.ACLSource = "no_service"
		v.Local = "no_service"
		return v
	}
	s := cfg.Service
	allowed := []*net.IPNet{}
	local := compileLocalRecordsP35(s.LocalDNS)
	if active != nil {
		allowed = active.allowed
		local = active.localRecords
		v.ACLSource = "applied_engine"
	} else {
		for _, raw := range s.AllowedNetworks {
			_, n, e := net.ParseCIDR(raw)
			if e == nil {
				allowed = append(allowed, n)
			}
		}
	}
	if client != "" {
		v.ACL = "not_in_configured_networks"
		if active != nil {
			v.ACL = "denied"
		}
		ip := net.ParseIP(client)
		for _, n := range allowed {
			if n != nil && n.Contains(ip) {
				v.ACL = "allowed"
				break
			}
		}
	}
	if s.Privacy != nil && s.Privacy.Enabled && s.Privacy.ECSMode != "" {
		v.ECSMode = s.Privacy.ECSMode
	}
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(domain), dns.StringToType[qtype])
	if reverseDNSMatchesF10(s.ReverseDNS, q) {
		v.ReverseMode = "configured_private_ptr"
	}
	if v.ACL == "denied" {
		v.Local = "blocked_by_acl"
		v.PolicyCache = "blocked_by_acl"
		return v
	}
	if a, ok := local.answer(q); ok {
		v.Local = "authoritative_local"
		rcode, n := a.Rcode, len(a.Answer)
		v.LocalRCode = &rcode
		v.LocalAnswerCount = &n
		v.PolicyCache = "local_answer"
		return v
	}
	if localName(domain) && !reverseDNSMatchesF10(s.ReverseDNS, q) {
		v.Local = "stock_local"
		v.PolicyCache = "stock_local"
		return v
	}
	if compiled == nil {
		return v
	}
	filter := compiled.EvaluateDomainFilterF10(domain, time.Now())
	v.DomainFilter = &filter
	if filter.Action == "block" {
		v.PolicyCache = "blocked_by_domain_filter"
		return v
	}
	if !compiled.DevicePoliciesActive() {
		v.PolicyCache = "global_cache_path"
		if s.CacheBytes <= 0 {
			v.PolicyCache = "disabled"
		}
		return v
	}
	if s.CacheBytes < 1024 || s.Performance == nil || !s.Performance.Enabled || !s.Performance.DevicePolicyCache {
		v.PolicyCache = "disabled"
		return v
	}
	if active != nil && active.policyCache == nil {
		v.PolicyCache = "disabled"
		return v
	}
	if s.Privacy != nil && s.Privacy.Enabled && s.Privacy.DNSSECMode == "require_ad" || s.DNS64 != nil && s.DNS64.Enabled {
		v.PolicyCache = "excluded_by_dnssec_or_dns64"
		return v
	}
	if client == "" {
		v.PolicyCache = "client_ip_required"
		return v
	}
	_, ok := policyCacheKeyP33(route, client, mac, q)
	v.PolicyCache = "ineligible_for_basic_query"
	if ok {
		v.PolicyCache = "eligible_for_basic_query"
	}
	return v
}

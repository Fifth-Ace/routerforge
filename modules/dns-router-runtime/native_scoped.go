package dnsrouter

import (
	"context"
	"errors"
	"strings"
)

// BuildScopedNativePlan projects only the portion of the policy representable
// as Keenetic suffix zones. The original resolver policy is never rewritten.
func BuildScopedNativePlan(cfg Config) (DomainSplitPlanL, error) {
	plan := buildDomainSplitPlan(cfg, 0, true)
	if !plan.Ready {
		return plan, errors.New(strings.Join(plan.Warnings, "; "))
	}
	return plan, nil
}

func scopedNativeDomains(rules []Rule) (map[string]bool, int, []string) {
	const exact, subdomains = 1, 2
	kinds := make(map[string]int, len(rules))
	names := make([]string, len(rules))
	for i, rule := range rules {
		domain, _ := normalizedDomain(rule.Domain) // the complete config was validated
		names[i] = domain
		// Avoid taking over Keenetic's own management name, including via its parent.
		const routerName = "my.keenetic.net"
		if !ValidScopedNativeZone(domain) || domain == routerName ||
			strings.HasSuffix(domain, "."+routerName) || strings.HasSuffix(routerName, "."+domain) {
			continue
		}
		switch rule.Match {
		case "suffix":
			kinds[domain] |= exact | subdomains
		case "exact":
			kinds[domain] |= exact
		case "subdomains":
			kinds[domain] |= subdomains
		}
	}
	zones := make(map[string]bool, len(kinds))
	for name, kind := range kinds {
		if kind == exact|subdomains {
			zones[name] = true
		}
	}
	var uncovered int
	var examples []string
	for i, name := range names {
		if coveredByNativeZone(name, zones) {
			continue
		}
		uncovered++
		if len(examples) < 3 {
			examples = append(examples, rules[i].Match+" "+name)
		}
	}
	return zones, uncovered, examples
}

func coveredByNativeZone(domain string, zones map[string]bool) bool {
	for domain != "" {
		if zones[domain] {
			return true
		}
		_, domain, _ = strings.Cut(domain, ".")
	}
	return false
}

// NativeNameServerSnapshot reads the canonical ndmc inventory, retaining row metadata.
func NativeNameServerSnapshot(ctx context.Context, executor NDMCExecutorM) (string, error) {
	raw, err := executor.Command(ctx, "show ip name-server")
	if err != nil {
		return "", err
	}
	return canonicalNDMCSnapshot(raw, scopedInventoryBytes)
}

func ValidScopedNativeZone(domain string) bool {
	normalized, err := normalizedDomain(domain)
	return err == nil && normalized == domain && strings.Contains(domain, ".") && !isProtected(domain) && len(domain) <= 200
}

// Bound bytes rather than zone count, including inventory rows owned by Keenetic.
const scopedInventoryBytes = 16 << 20

type scopedNDMC struct{}

func (scopedNDMC) Command(ctx context.Context, command string) (string, error) {
	size := 65536
	if command == "show ip name-server" {
		size = scopedInventoryBytes
	}
	return runNDMC(ctx, command, size)
}

func NewScopedNDMC() NDMCExecutorM { return scopedNDMC{} }

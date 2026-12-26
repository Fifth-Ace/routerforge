package dnsrouter

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ScopedNativeZones uses the same suffix and listener validation as managed DNS.
func ScopedNativeZones(cfg Config) ([]DomainSplitZoneL, error) {
	for _, rule := range cfg.Rules {
		domain, err := normalizedDomain(rule.Domain)
		if err != nil || rule.Match != "suffix" || !ValidScopedNativeZone(domain) {
			return nil, fmt.Errorf("Keenetic DNS requires a safe suffix rule: %s", rule.Domain)
		}
	}
	plan := buildDomainSplitPlan(cfg, 0)
	if !plan.Ready {
		return nil, errors.New(strings.Join(plan.Warnings, "; "))
	}
	return plan.Zones, nil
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

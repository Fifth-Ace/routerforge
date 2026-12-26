package dnsrouter

import "context"

// ScopedNativeZones uses the same suffix and listener validation as managed DNS.
func ScopedNativeZones(cfg Config) ([]DomainSplitZoneL, error) {
	_, zones, err := managedZonesLimitedN(cfg, 63)
	return zones, err
}

// NativeNameServerSnapshot reads the canonical ndmc inventory, retaining row metadata.
func NativeNameServerSnapshot(ctx context.Context, executor NDMCExecutorM) (string, error) {
	return trialSnapshotM(ctx, executor)
}

func ValidScopedNativeZone(domain string) bool {
	normalized, err := normalizedDomain(domain)
	return err == nil && normalized == domain && !isProtected(domain) && len(domain) <= 200
}

package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/releasetransport"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

var (
	releaseChannel       = initialReleaseChannel()
	releaseTarget        string
	releaseRuntimeGOARCH = runtime.GOARCH
	releaseConfigMu      sync.RWMutex
)

const (
	routerForgeReleaseSyncInterval = 30 * time.Minute
	routerForgeReleaseMaxBytes     = 512 << 10
	routerForgeCanonicalRepository = "Fifth-Ace/routerforge"
	routerForgeLegacyRepository    = "Fifth-Ace/dns-monitor"
	routerForgeReleaseChannelFile  = "/opt/etc/routerforge/release-channel"
)

type catalogRelease struct {
	Channel            string   `json:"channel,omitempty"`
	Version            string   `json:"version,omitempty"`
	Package            string   `json:"package,omitempty"`
	Asset              string   `json:"asset,omitempty"`
	SHA256             string   `json:"sha256,omitempty"`
	URL                string   `json:"url,omitempty"`
	CanonicalURL       string   `json:"canonical_url,omitempty"`
	MinCoreVersion     string   `json:"min_core_version,omitempty"`
	Architecture       string   `json:"architecture,omitempty"`
	SizeBytes          uint64   `json:"size_bytes,omitempty"`
	InstalledSizeBytes uint64   `json:"installed_size_bytes,omitempty"`
	Depends            []string `json:"depends,omitempty"`
	Conflicts          []string `json:"conflicts,omitempty"`
}

type routerForgeReleaseIndex struct {
	SchemaVersion int              `json:"schema_version"`
	Channel       string           `json:"channel"`
	Target        string           `json:"target,omitempty"`
	GeneratedAt   string           `json:"generated_at,omitempty"`
	Commit        string           `json:"commit,omitempty"`
	Components    []catalogRelease `json:"components"`
}

type routerForgeReleaseStatus struct {
	Channel      string `json:"channel"`
	Target       string `json:"target,omitempty"`
	TargetSource string `json:"target_source,omitempty"`
	Experimental bool   `json:"experimental,omitempty"`
	Supported    bool   `json:"supported"`
	URL          string `json:"url,omitempty"`
	Source       string `json:"source"`
	Online       bool   `json:"online"`
	LastSync     string `json:"last_sync,omitempty"`
	Error        string `json:"error,omitempty"`
}

var routerForgeReleaseState struct {
	mu          sync.Mutex
	initialized bool
	refreshing  bool
	lastAttempt time.Time
	doc         routerForgeReleaseIndex
	status      routerForgeReleaseStatus
}

func normalizeReleaseChannelValue(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "dev":
		return "dev", true
	case "stable":
		return "stable", true
	case "beta":
		return "beta", true
	default:
		return "", false
	}
}

func defaultReleaseChannel() string {
	value := strings.ToLower(strings.TrimSpace(version))
	if value == "dev" || strings.Contains(value, "-dev") || strings.Contains(value, "~dev.") {
		return "dev"
	}
	if strings.Contains(value, "-beta") || strings.Contains(value, "~beta.") {
		return "beta"
	}
	return "stable"
}

func initialReleaseChannel() string {
	data, err := os.ReadFile(routerForgeReleaseChannelFile)
	if err == nil {
		if channel, ok := normalizeReleaseChannelValue(string(data)); ok {
			return channel
		}
	}
	return defaultReleaseChannel()
}

func normalizedReleaseChannel() string {
	releaseConfigMu.RLock()
	value := releaseChannel
	releaseConfigMu.RUnlock()
	if channel, ok := normalizeReleaseChannelValue(value); ok {
		return channel
	}
	return defaultReleaseChannel()
}

func normalizedReleaseTarget() string {
	switch strings.ToLower(strings.TrimSpace(releaseTarget)) {
	case "aarch64-3.10":
		return "aarch64-3.10"
	case "mips-3.4":
		return "mips-3.4"
	case "mipsel-3.4":
		return "mipsel-3.4"
	}

	switch releaseRuntimeGOARCH {
	case "arm64":
		return "aarch64-3.10"
	case "mips":
		return "mips-3.4"
	case "mipsle":
		return "mipsel-3.4"
	default:
		return ""
	}
}

func releaseTargetExperimental(target string) bool {
	return target == "mips-3.4" || target == "mipsel-3.4"
}

func releaseChannelSupported(channel, target string) bool {
	if target == "" {
		return false
	}
	if channel == "dev" {
		return target == "aarch64-3.10"
	}
	return channel == "beta" || channel == "stable"
}

func resetRouterForgeReleaseState() {
	routerForgeReleaseState.mu.Lock()
	routerForgeReleaseState.initialized = false
	routerForgeReleaseState.refreshing = false
	routerForgeReleaseState.lastAttempt = time.Time{}
	routerForgeReleaseState.doc = routerForgeReleaseIndex{}
	routerForgeReleaseState.status = routerForgeReleaseStatus{}
	routerForgeReleaseState.mu.Unlock()
}

func setReleaseChannel(value string) error {
	channel, ok := normalizeReleaseChannelValue(value)
	if !ok {
		return fmt.Errorf("unsupported RouterForge release channel %q", value)
	}
	target := normalizedReleaseTarget()
	if !releaseChannelSupported(channel, target) {
		if target == "" {
			return fmt.Errorf("unsupported RouterForge runtime architecture %q", releaseRuntimeGOARCH)
		}
		return fmt.Errorf("RouterForge %s is unavailable for target %s", channel, target)
	}
	if err := os.MkdirAll(filepath.Dir(routerForgeReleaseChannelFile), 0755); err != nil {
		return err
	}
	if err := safety.WriteFileAtomic(routerForgeReleaseChannelFile, []byte(channel+"\n"), 0644); err != nil {
		return err
	}
	releaseConfigMu.Lock()
	releaseChannel = channel
	releaseConfigMu.Unlock()
	resetRouterForgeReleaseState()
	return nil
}

func routerForgeReleaseIndexAssetName() string {
	channel := normalizedReleaseChannel()
	target := normalizedReleaseTarget()
	if !releaseChannelSupported(channel, target) {
		return ""
	}
	if channel == "dev" {
		return releasetransport.DevFullIndexAsset
	}
	if target == "aarch64-3.10" {
		return fmt.Sprintf("routerforge-%s-index.json", channel)
	}
	return fmt.Sprintf("routerforge-%s-index-%s.json", channel, target)
}

func routerForgeReleaseIndexURLs() []string {
	return releasetransport.Candidates("routerforge-"+normalizedReleaseChannel(), routerForgeReleaseIndexAssetName())
}

func routerForgeReleaseIndexURL() string {
	urls := routerForgeReleaseIndexURLs()
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

func validRouterForgeReleaseURL(value string) bool {
	_, _, ok := releasetransport.GitHubAsset(value)
	return ok
}

func routerForgeReleaseDownloadURLs(release catalogRelease) []string {
	for _, candidate := range []string{release.CanonicalURL, release.URL} {
		tag, asset, ok := releasetransport.GitHubAsset(candidate)
		if ok && asset == release.Asset {
			return releasetransport.Candidates(tag, asset)
		}
	}
	return nil
}

func routerForgeReleaseCachePath() string {
	channel := normalizedReleaseChannel()
	target := normalizedReleaseTarget()
	name := "release-index-" + channel
	if channel == "dev" {
		name += "-full"
	}

	if target != "aarch64-3.10" {
		name += "-" + target
	}

	return "/opt/var/cache/routerforge/" + name + ".json"
}

func routerForgeReleaseSnapshot() (routerForgeReleaseIndex, routerForgeReleaseStatus) {
	routerForgeReleaseState.mu.Lock()
	defer routerForgeReleaseState.mu.Unlock()

	if !routerForgeReleaseState.initialized {
		channel := normalizedReleaseChannel()
		target := normalizedReleaseTarget()
		supported := releaseChannelSupported(channel, target)
		status := routerForgeReleaseStatus{
			Channel:      channel,
			Target:       target,
			TargetSource: "runtime",
			Experimental: releaseTargetExperimental(target),
			Supported:    supported,
			URL:          routerForgeReleaseIndexURL(),
			Source:       "none",
			Online:       false,
		}
		if !supported {
			if target == "" {
				status.Error = fmt.Sprintf("unsupported RouterForge runtime architecture %q", releaseRuntimeGOARCH)
			} else {
				status.Error = fmt.Sprintf("RouterForge %s is unavailable for target %s", channel, target)
			}
		}
		routerForgeReleaseState.doc = routerForgeReleaseIndex{
			SchemaVersion: 1,
			Channel:       channel,
			Target:        target,
			Components:    []catalogRelease{},
		}
		routerForgeReleaseState.status = status

		if supported {
			if data, err := os.ReadFile(routerForgeReleaseCachePath()); err == nil {
				if cached, parseErr := parseRouterForgeReleaseTransportIndex(data); parseErr == nil {
					routerForgeReleaseState.doc = cached
					routerForgeReleaseState.status.Source = "cache"
				}
			}
		}
		routerForgeReleaseState.initialized = true
	}

	if !routerForgeReleaseState.status.Supported {
		return routerForgeReleaseState.doc, routerForgeReleaseState.status
	}

	now := time.Now()
	if !routerForgeReleaseState.refreshing &&
		(routerForgeReleaseState.lastAttempt.IsZero() ||
			now.Sub(routerForgeReleaseState.lastAttempt) >= routerForgeReleaseSyncInterval) {
		routerForgeReleaseState.refreshing = true
		routerForgeReleaseState.lastAttempt = now
		go refreshRouterForgeReleaseIndex()
	}

	return routerForgeReleaseState.doc, routerForgeReleaseState.status
}

func forceRefreshRouterForgeReleaseIndex() routerForgeReleaseStatus {
	routerForgeReleaseState.mu.Lock()
	if !routerForgeReleaseState.initialized {
		routerForgeReleaseState.mu.Unlock()
		_, status := routerForgeReleaseSnapshot()
		if !status.Supported {
			return status
		}
		return waitRouterForgeReleaseRefresh(10 * time.Second)
	}
	if !routerForgeReleaseState.status.Supported {
		status := routerForgeReleaseState.status
		routerForgeReleaseState.mu.Unlock()
		return status
	}
	if routerForgeReleaseState.refreshing {
		routerForgeReleaseState.mu.Unlock()
		return waitRouterForgeReleaseRefresh(10 * time.Second)
	}
	routerForgeReleaseState.refreshing = true
	routerForgeReleaseState.lastAttempt = time.Now()
	routerForgeReleaseState.mu.Unlock()

	refreshRouterForgeReleaseIndex()
	routerForgeReleaseState.mu.Lock()
	status := routerForgeReleaseState.status
	routerForgeReleaseState.mu.Unlock()
	return status
}

func waitRouterForgeReleaseRefresh(timeout time.Duration) routerForgeReleaseStatus {
	deadline := time.Now().Add(timeout)
	for {
		routerForgeReleaseState.mu.Lock()
		refreshing := routerForgeReleaseState.refreshing
		status := routerForgeReleaseState.status
		routerForgeReleaseState.mu.Unlock()
		if !refreshing || time.Now().After(deadline) {
			return status
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func fetchRouterForgeReleaseIndexURL(client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RouterForge/"+version)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release index HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, routerForgeReleaseMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > routerForgeReleaseMaxBytes {
		return nil, fmt.Errorf("release index exceeds %d bytes", routerForgeReleaseMaxBytes)
	}
	return data, nil
}

// startRouterForgeReleasePolling keeps the release catalog current even when
// the browser and App Center are closed. It does not install any packages.
func startRouterForgeReleasePolling() {
	go func() {
		// Allow Core to finish starting before its first network request.
		time.Sleep(15 * time.Second)
		for {
			forceRefreshRouterForgeReleaseIndex()
			refreshCatalog()
			time.Sleep(routerForgeReleaseSyncInterval)
		}
	}()
}

func refreshRouterForgeReleaseIndex() {
	client := releasetransport.Client(8 * time.Second)
	var (
		data []byte
		url  string
		err  error
	)
	// Only a byte-identical last-known GitHub snapshot may be served by the
	// rolling mirror. A newer or older uncorroborated index fails closed.
	cachePath := routerForgeReleaseCachePath()
	trusted, _ := os.ReadFile(cachePath)
	var doc routerForgeReleaseIndex
	var attempts []string
	for _, candidate := range routerForgeReleaseIndexURLs() {
		data, err = fetchRouterForgeReleaseIndexURL(client, candidate)
		if err == nil {
			doc, err = parseRouterForgeReleaseTransportIndex(data)
		}
		if err == nil && releasetransport.IsMirror(candidate) && !releasetransport.MirrorIndexMatches(data, trusted) {
			err = fmt.Errorf("Forgejo rolling index has no matching trusted snapshot")
		}
		if err == nil {
			url = candidate
			break
		}
		attempts = append(attempts, candidate+": "+err.Error())
	}
	if url == "" {
		err = fmt.Errorf("release index unavailable: %s", strings.Join(attempts, "; "))
	}
	if cachePath != routerForgeReleaseCachePath() {
		err = fmt.Errorf("release selection changed during refresh")
	}
	if err == nil && !releasetransport.IsMirror(url) {
		cache := cachePath
		if mkErr := os.MkdirAll(filepath.Dir(cache), 0755); mkErr == nil {
			_ = safety.WriteFileAtomic(cache, data, 0644)
		}
	}

	routerForgeReleaseState.mu.Lock()
	defer routerForgeReleaseState.mu.Unlock()
	routerForgeReleaseState.refreshing = false
	if err != nil {
		routerForgeReleaseState.status.Online = false
		routerForgeReleaseState.status.Error = err.Error()
		return
	}

	target := normalizedReleaseTarget()
	routerForgeReleaseState.doc = doc
	routerForgeReleaseState.status = routerForgeReleaseStatus{
		Channel:      doc.Channel,
		Target:       target,
		TargetSource: "runtime",
		Experimental: releaseTargetExperimental(target),
		Supported:    true,
		URL:          url,
		Source:       "remote",
		Online:       true,
		LastSync:     time.Now().UTC().Format(time.RFC3339),
	}
}

func validateCatalogReleaseMetadata(release catalogRelease, target string) error {
	if release.Architecture != "" && target != "" && release.Architecture != target {
		return fmt.Errorf("%s: release architecture %q does not match target %q", release.Package, release.Architecture, target)
	}
	for _, values := range [][]string{release.Depends, release.Conflicts} {
		for _, pkg := range values {
			if !safeCatalogPackageName(pkg) {
				return fmt.Errorf("%s: unsafe package metadata %q", release.Package, pkg)
			}
		}
	}
	return nil
}

// Keep legacy parsing available for the pinned transition tests, but the new
// Dev transport accepts only the complete release. A legacy cache or a
// truncated full index must not silently hide the optional Server Module.
func parseRouterForgeReleaseTransportIndex(data []byte) (routerForgeReleaseIndex, error) {
	doc, err := parseRouterForgeReleaseIndex(data)
	if err != nil || doc.Channel != "dev" {
		return doc, err
	}
	expected := map[string]bool{}
	for _, name := range []string{"core", "dns", "admin", "monitoring", "network-tools", "nfqws-manager", "antiscan-manager", "port-access-manager", "crowdsec-manager", "dns-router", "profiling", "server-manager"} {
		expected["routerforge-"+name] = true
	}
	if doc.Target != "aarch64-3.10" || len(doc.Components) != len(expected) {
		return doc, fmt.Errorf("unexpected full Dev release set")
	}
	for _, row := range doc.Components {
		if !expected[row.Package] {
			return doc, fmt.Errorf("unexpected full Dev package %q", row.Package)
		}
		delete(expected, row.Package)
	}
	return doc, nil
}

func parseRouterForgeReleaseIndex(data []byte) (routerForgeReleaseIndex, error) {
	var doc routerForgeReleaseIndex
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, err
	}
	if doc.SchemaVersion != 1 {
		return doc, fmt.Errorf("unsupported release schema_version %d", doc.SchemaVersion)
	}
	if doc.Channel != normalizedReleaseChannel() {
		return doc, fmt.Errorf("unexpected release channel %q", doc.Channel)
	}
	if doc.Target != "" && doc.Target != normalizedReleaseTarget() {
		return doc, fmt.Errorf(
			"unexpected release target %q (expected %q)",
			doc.Target,
			normalizedReleaseTarget(),
		)
	}
	if len(doc.Components) > 128 {
		return doc, fmt.Errorf("too many release components")
	}

	seen := map[string]struct{}{}
	for i := range doc.Components {
		release := &doc.Components[i]
		release.Channel = doc.Channel
		if !safeCatalogID(release.Package) || release.Version == "" {
			return doc, fmt.Errorf("invalid release package/version")
		}
		if release.Asset == "" || strings.Contains(release.Asset, "/") || strings.Contains(release.Asset, "..") {
			return doc, fmt.Errorf("%s: invalid asset", release.Package)
		}
		if len(release.SHA256) != 64 {
			return doc, fmt.Errorf("%s: invalid SHA256 length", release.Package)
		}
		if _, err := hex.DecodeString(release.SHA256); err != nil {
			return doc, fmt.Errorf("%s: invalid SHA256", release.Package)
		}
		if !validRouterForgeReleaseURL(release.URL) || !strings.HasSuffix(release.URL, "/"+release.Asset) {
			return doc, fmt.Errorf("%s: invalid release URL", release.Package)
		}
		if release.CanonicalURL != "" && (!validRouterForgeReleaseURL(release.CanonicalURL) || !strings.HasSuffix(release.CanonicalURL, "/"+release.Asset)) {
			return doc, fmt.Errorf("%s: invalid canonical release URL", release.Package)
		}
		if err := validateCatalogReleaseMetadata(*release, normalizedReleaseTarget()); err != nil {
			return doc, err
		}
		if _, exists := seen[release.Package]; exists {
			return doc, fmt.Errorf("duplicate release package %s", release.Package)
		}
		seen[release.Package] = struct{}{}
	}
	return doc, nil
}

func applyRouterForgeReleasePlanMetadata(plan *catalogInstallPlan, release catalogRelease, target string) {
	if plan == nil || plan.Method != "routerforge-release" {
		return
	}
	tag := "routerforge-" + release.Channel
	base := fmt.Sprintf(
		"https://github.com/%s/releases/download/%s",
		routerForgeCanonicalRepository,
		tag,
	)
	plan.Repository = tag
	plan.RepositoryURL = base
	plan.ChecksumURL = base + "/" + tag + "-SHA256SUMS"
	if release.Channel == "dev" {
		plan.ChecksumURL = base + "/" + releasetransport.DevFullSumsAsset
	}
	if target != "" {
		plan.AssetTemplate = "{package}_{version}_" + target + ".ipk"
	}
}

func applyRouterForgeReleaseIndex(snapshot *catalogSnapshot) {
	doc, status := routerForgeReleaseSnapshot()
	snapshot.Release = status

	byPackage := make(map[string]catalogRelease, len(doc.Components))
	for _, release := range doc.Components {
		byPackage[release.Package] = release
	}

	for i := range snapshot.Modules {
		item := &snapshot.Modules[i]
		pkg := routerForgePackageForItem(*item)
		if pkg == "" {
			continue
		}
		release, ok := byPackage[pkg]
		if !ok {
			continue
		}

		item.Release = release
		item.AvailableVersion = release.Version
		item.VersionSource = "release-index"
		if release.Architecture != "" || release.SizeBytes > 0 || release.InstalledSizeBytes > 0 || len(release.Depends) > 0 || len(release.Conflicts) > 0 {
			item.PackageMeta = &catalogPackageMetadata{
				Architecture:       release.Architecture,
				DownloadSizeBytes:  release.SizeBytes,
				InstalledSizeBytes: release.InstalledSizeBytes,
				Depends:            append([]string(nil), release.Depends...),
				Conflicts:          append([]string(nil), release.Conflicts...),
				Source:             "release-index",
			}
		}
		item.Conflicts = append([]string(nil), release.Conflicts...)
		item.UpdateAvailable = item.Installed && item.Version != "" && item.Version != release.Version
		applyRouterForgeReleasePlanMetadata(&item.Install, release, status.Target)
		applyRouterForgeReleasePlanMetadata(&item.Update, release, status.Target)
		if status.Target != "" {
			item.Install.AssetTemplate = "{package}_{version}_" + status.Target + ".ipk"
			item.Update.AssetTemplate = "{package}_{version}_" + status.Target + ".ipk"
			for hintIndex := range item.Compatibility.Hints {
				item.Compatibility.Hints[hintIndex] = strings.ReplaceAll(
					item.Compatibility.Hints[hintIndex],
					"ARM64",
					status.Target,
				)
			}
		}

		if item.ID == "routerforge-core" {
			item.Update = catalogInstallPlan{
				Method:   "routerforge-release",
				Packages: []string{release.Package},
				Notes: []string{
					"Core обновляется отдельно от модулей.",
					"Asset и SHA256 берутся из release index выбранного канала.",
				},
			}
			applyRouterForgeReleasePlanMetadata(&item.Update, release, status.Target)
			continue
		}

		if item.Publisher.ID == "routerforge" || item.Managed {
			if len(item.Install.Packages) == 0 {
				item.Install.Packages = []string{release.Package}
			}
			if len(item.Update.Packages) == 0 {
				item.Update.Packages = []string{release.Package}
			}
		}
	}

	// Server Module is optional in Dev and Beta; keep it hidden if not released.
	filtered := snapshot.Modules[:0]
	for _, item := range snapshot.Modules {
		if item.ID == "server-manager" && !item.Installed && ((status.Channel != "dev" && status.Channel != "beta") || item.Release.Version == "") {
			continue
		}
		filtered = append(filtered, item)
	}
	snapshot.Modules = filtered
	for i := range snapshot.Modules {
		snapshot.Modules[i].Actions = deriveCatalogActions(snapshot.Modules[i])
		if !status.Supported && routerForgePackageForItem(snapshot.Modules[i]) != "" {
			snapshot.Modules[i].Actions.Install = false
			snapshot.Modules[i].Actions.Update = false
			snapshot.Modules[i].Actions.Reason = status.Error
		}
	}
	for i := range snapshot.Integrations {
		snapshot.Integrations[i].Actions = deriveCatalogActions(snapshot.Integrations[i])
	}
}

func routerForgePackageForItem(item catalogItem) string {
	if item.ID == "routerforge-core" {
		return "routerforge-core"
	}
	for _, pkg := range item.Detection.Packages {
		if strings.HasPrefix(pkg, "routerforge-") {
			return pkg
		}
	}
	for _, pkg := range item.Install.Packages {
		if strings.HasPrefix(pkg, "routerforge-") {
			return pkg
		}
	}
	return ""
}

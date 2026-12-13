package main

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const (
	routerForgeRegistrySyncInterval = time.Hour
	routerForgeRegistryMaxBytes     = 2 << 20
)

func routerForgeRegistryRemoteURLs() []string {
	ref := "dev"
	if normalizedReleaseChannel() == "stable" {
		ref = "main"
	}
	repositories := []string{
		routerForgeCanonicalRepository,
		routerForgeLegacyRepository,
	}
	urls := make([]string, 0, len(repositories))
	for _, repository := range repositories {
		urls = append(
			urls,
			fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/marketplace/registry/index.json", repository, ref),
		)
	}
	return urls
}

func routerForgeRegistryRemoteURL() string {
	return routerForgeRegistryRemoteURLs()[0]
}

func routerForgeRegistryCacheFile() string {
	return "/opt/var/cache/routerforge/marketplace-index-" + normalizedReleaseChannel() + ".json"
}

//go:embed embedded/marketplace-index.json
var bundledRouterForgeRegistry []byte

type catalogPublisher struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

type catalogTrust struct {
	Status     string `json:"status,omitempty"`
	ReviewedBy string `json:"reviewed_by,omitempty"`
	Note       string `json:"note,omitempty"`
}

type catalogProvenance struct {
	PublisherID    string `json:"publisher_id,omitempty"`
	PublisherURL   string `json:"publisher_url,omitempty"`
	ProjectURL     string `json:"project_url,omitempty"`
	Source         string `json:"source,omitempty"`
	ManifestSource string `json:"manifest_source,omitempty"`
	RegistrySource string `json:"registry_source,omitempty"`
}

type catalogLifecycleTrust struct {
	Status string `json:"status,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type catalogActions struct {
	Install bool   `json:"install"`
	Update  bool   `json:"update"`
	Remove  bool   `json:"remove"`
	Reason  string `json:"reason,omitempty"`
}

type catalogLifecycleStep struct {
	Type          string   `json:"type"`
	Packages      []string `json:"packages,omitempty"`
	Args          []string `json:"args,omitempty"`
	Path          string   `json:"path,omitempty"`
	Content       string   `json:"content,omitempty"`
	IgnoreFailure bool     `json:"ignore_failure,omitempty"`
}

type routerForgeRegistryDocument struct {
	SchemaVersion int           `json:"schema_version"`
	RegistryID    string        `json:"registry_id"`
	Brand         string        `json:"brand"`
	Revision      string        `json:"revision"`
	Entries       []catalogItem `json:"entries"`
}

type routerForgeRegistryStatus struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	Source        string `json:"source"`
	Online        bool   `json:"online"`
	SchemaVersion int    `json:"schema_version"`
	Revision      string `json:"revision,omitempty"`
	LastSync      string `json:"last_sync,omitempty"`
	Error         string `json:"error,omitempty"`
}

var routerForgeRegistryState struct {
	mu          sync.Mutex
	initialized bool
	refreshing  bool
	lastAttempt time.Time
	doc         routerForgeRegistryDocument
	status      routerForgeRegistryStatus
}

func routerForgeRegistrySnapshot() (routerForgeRegistryDocument, routerForgeRegistryStatus) {
	routerForgeRegistryState.mu.Lock()
	defer routerForgeRegistryState.mu.Unlock()

	if !routerForgeRegistryState.initialized {
		doc, err := parseRouterForgeRegistry(bundledRouterForgeRegistry)
		if err != nil {
			panic("invalid bundled RouterForge registry: " + err.Error())
		}
		routerForgeRegistryState.doc = doc
		routerForgeRegistryState.status = routerForgeRegistryStatus{
			ID:            doc.RegistryID,
			URL:           routerForgeRegistryRemoteURL(),
			Source:        "bundled",
			Online:        false,
			SchemaVersion: doc.SchemaVersion,
			Revision:      doc.Revision,
		}

		if data, err := os.ReadFile(routerForgeRegistryCacheFile()); err == nil {
			if cached, parseErr := parseRouterForgeRegistry(data); parseErr == nil {
				routerForgeRegistryState.doc = cached
				routerForgeRegistryState.status.Source = "cache"
				routerForgeRegistryState.status.SchemaVersion = cached.SchemaVersion
				routerForgeRegistryState.status.Revision = cached.Revision
			}
		}
		routerForgeRegistryState.initialized = true
	}

	now := time.Now()
	if !routerForgeRegistryState.refreshing && (routerForgeRegistryState.lastAttempt.IsZero() || now.Sub(routerForgeRegistryState.lastAttempt) >= routerForgeRegistrySyncInterval) {
		routerForgeRegistryState.refreshing = true
		routerForgeRegistryState.lastAttempt = now
		go refreshRouterForgeRegistry()
	}

	return routerForgeRegistryState.doc, routerForgeRegistryState.status
}

func forceRefreshRouterForgeRegistry() routerForgeRegistryStatus {
	routerForgeRegistryState.mu.Lock()
	if !routerForgeRegistryState.initialized {
		routerForgeRegistryState.mu.Unlock()
		_, _ = routerForgeRegistrySnapshot()
		return waitRouterForgeRegistryRefresh(8 * time.Second)
	}
	if routerForgeRegistryState.refreshing {
		routerForgeRegistryState.mu.Unlock()
		return waitRouterForgeRegistryRefresh(8 * time.Second)
	}
	routerForgeRegistryState.refreshing = true
	routerForgeRegistryState.lastAttempt = time.Now()
	routerForgeRegistryState.mu.Unlock()

	refreshRouterForgeRegistry()
	routerForgeRegistryState.mu.Lock()
	status := routerForgeRegistryState.status
	routerForgeRegistryState.mu.Unlock()
	return status
}

func waitRouterForgeRegistryRefresh(timeout time.Duration) routerForgeRegistryStatus {
	deadline := time.Now().Add(timeout)
	for {
		routerForgeRegistryState.mu.Lock()
		refreshing := routerForgeRegistryState.refreshing
		status := routerForgeRegistryState.status
		routerForgeRegistryState.mu.Unlock()
		if !refreshing || time.Now().After(deadline) {
			return status
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func fetchRouterForgeRegistryURL(client *http.Client, url string) ([]byte, error) {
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
		return nil, fmt.Errorf("registry HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, routerForgeRegistryMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > routerForgeRegistryMaxBytes {
		return nil, fmt.Errorf("registry exceeds %d bytes", routerForgeRegistryMaxBytes)
	}
	return data, nil
}

func refreshRouterForgeRegistry() {
	ctxClient := &http.Client{Timeout: 6 * time.Second}
	var (
		data []byte
		url  string
		err  error
	)
	var attempts []string
	for _, candidate := range routerForgeRegistryRemoteURLs() {
		data, err = fetchRouterForgeRegistryURL(ctxClient, candidate)
		if err == nil {
			url = candidate
			break
		}
		attempts = append(attempts, candidate+": "+err.Error())
	}
	if url == "" {
		err = fmt.Errorf("registry unavailable: %s", strings.Join(attempts, "; "))
	}

	var doc routerForgeRegistryDocument
	if err == nil {
		doc, err = parseRouterForgeRegistry(data)
	}
	if err == nil {
		if mkErr := os.MkdirAll(filepath.Dir(routerForgeRegistryCacheFile()), 0755); mkErr == nil {
			_ = safety.WriteFileAtomic(routerForgeRegistryCacheFile(), data, 0644)
		}
	}

	routerForgeRegistryState.mu.Lock()
	defer routerForgeRegistryState.mu.Unlock()
	routerForgeRegistryState.refreshing = false
	if err != nil {
		routerForgeRegistryState.status.Online = false
		routerForgeRegistryState.status.Error = err.Error()
		return
	}
	routerForgeRegistryState.doc = doc
	routerForgeRegistryState.status = routerForgeRegistryStatus{
		ID:            doc.RegistryID,
		URL:           url,
		Source:        "remote",
		Online:        true,
		SchemaVersion: doc.SchemaVersion,
		Revision:      doc.Revision,
		LastSync:      time.Now().UTC().Format(time.RFC3339),
	}
}

func canonicalizeRouterForgeRegistryURL(value string) string {
	return strings.ReplaceAll(value, routerForgeLegacyRepository, routerForgeCanonicalRepository)
}

func canonicalizeRouterForgeRegistryPlan(plan *catalogInstallPlan) {
	plan.RepositoryURL = canonicalizeRouterForgeRegistryURL(plan.RepositoryURL)
	plan.InstallerURL = canonicalizeRouterForgeRegistryURL(plan.InstallerURL)
	plan.ChecksumURL = canonicalizeRouterForgeRegistryURL(plan.ChecksumURL)
}

func canonicalizeRouterForgeRegistry(doc *routerForgeRegistryDocument) {
	for i := range doc.Entries {
		item := &doc.Entries[i]
		if item.Publisher.ID != "routerforge" {
			continue
		}
		item.Publisher.URL = canonicalizeRouterForgeRegistryURL(item.Publisher.URL)
		item.ProjectURL = canonicalizeRouterForgeRegistryURL(item.ProjectURL)
		canonicalizeRouterForgeRegistryPlan(&item.Install)
		canonicalizeRouterForgeRegistryPlan(&item.Update)
		canonicalizeRouterForgeRegistryPlan(&item.Remove)
	}
}

func parseRouterForgeRegistry(data []byte) (routerForgeRegistryDocument, error) {
	var doc routerForgeRegistryDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, err
	}
	if err := validateRouterForgeRegistry(doc); err != nil {
		return doc, err
	}
	canonicalizeRouterForgeRegistry(&doc)
	return doc, nil
}

func validCatalogVersionSource(value string) bool {
	switch value {
	case "", "opkg", "binary", "service", "file", "manual", "release-index":
		return true
	default:
		return false
	}
}

func validateCatalogWebMetadata(meta *catalogWebMetadata) error {
	if meta == nil {
		return nil
	}
	if meta.Port < 1 || meta.Port > 65535 {
		return fmt.Errorf("web port must be between 1 and 65535")
	}
	if meta.Scheme != "" && meta.Scheme != "http" && meta.Scheme != "https" {
		return fmt.Errorf("web scheme must be http or https")
	}
	if meta.Mode == "" {
		return fmt.Errorf("web mode is required")
	}
	switch meta.Mode {
	case "external-only", "probe-required", "embedded-supported", "unsupported-version":
	default:
		return fmt.Errorf("web mode must be external-only, probe-required, embedded-supported, or unsupported-version")
	}
	if meta.Path != "" {
		if !strings.HasPrefix(meta.Path, "/") || strings.ContainsAny(meta.Path, "\r\n") {
			return fmt.Errorf("web path must be an absolute local path")
		}
	}
	if meta.Embed && meta.Mode != "embedded-supported" && meta.Mode != "probe-required" {
		return fmt.Errorf("web embed requires embedded-supported or probe-required mode")
	}
	return nil
}

func validateRouterForgeRegistry(doc routerForgeRegistryDocument) error {
	if doc.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schema_version %d", doc.SchemaVersion)
	}
	if doc.RegistryID != "routerforge-community" {
		return fmt.Errorf("unexpected registry_id %q", doc.RegistryID)
	}
	if doc.Brand != "RouterForge" {
		return fmt.Errorf("unexpected brand %q", doc.Brand)
	}
	if len(doc.Entries) > 512 {
		return fmt.Errorf("too many registry entries")
	}

	seen := make(map[string]struct{}, len(doc.Entries))
	for _, item := range doc.Entries {
		if !safeCatalogID(item.ID) {
			return fmt.Errorf("invalid registry id %q", item.ID)
		}
		if _, ok := seen[item.ID]; ok {
			return fmt.Errorf("duplicate registry id %q", item.ID)
		}
		seen[item.ID] = struct{}{}
		if item.Kind != "module" && item.Kind != "integration" {
			return fmt.Errorf("%s: invalid kind %q", item.ID, item.Kind)
		}
		if item.Name == "" || item.Publisher.Name == "" {
			return fmt.Errorf("%s: name/publisher required", item.ID)
		}
		if !validTrustStatus(item.Trust.Status) {
			return fmt.Errorf("%s: invalid trust status %q", item.ID, item.Trust.Status)
		}
		if item.Trust.Status == "official" && item.Publisher.ID != "routerforge" {
			return fmt.Errorf("%s: only RouterForge publisher may be official", item.ID)
		}
		if !validCatalogVersionSource(item.VersionSource) {
			return fmt.Errorf("%s: invalid version_source %q", item.ID, item.VersionSource)
		}
		for _, pkg := range item.Conflicts {
			if !safeCatalogPackageName(pkg) {
				return fmt.Errorf("%s: unsafe conflict package %q", item.ID, pkg)
			}
		}
		if err := validateCatalogWebMetadata(item.Web); err != nil {
			return fmt.Errorf("%s: %w", item.ID, err)
		}
		for _, plan := range []catalogInstallPlan{item.Install, item.Update, item.Remove} {
			if err := validateCatalogPlan(plan); err != nil {
				return fmt.Errorf("%s: %w", item.ID, err)
			}
		}
	}
	return nil
}

func validateCatalogPlan(plan catalogInstallPlan) error {
	if plan.Method == "" {
		return nil
	}
	switch plan.Method {
	case "routerforge-release", "opkg", "structured", "manual", "official-script", "local-script", "release-deploy", "verified-ipk", "verified-ipk-target":
	default:
		return fmt.Errorf("unsupported lifecycle method %q", plan.Method)
	}
	if plan.Method == "official-script" {
		if err := validateOfficialScriptPlan(plan); err != nil {
			return err
		}
	}
	if plan.Method == "local-script" {
		if err := validateLocalScriptPlan(plan); err != nil {
			return err
		}
	}
	if plan.Method == "verified-ipk" || plan.Method == "verified-ipk-target" {
		if len(plan.Packages) != 1 {
			return fmt.Errorf("verified-ipk requires exactly one package")
		}
		validateAsset := func(asset catalogVerifiedIPKAsset) error {
			if !validVerifiedIPKURL(asset.InstallerURL) {
				return fmt.Errorf("verified-ipk URL must be an immutable GitHub Release .ipk asset")
			}
			if len(asset.ExpectedSHA256) != 64 {
				return fmt.Errorf("verified-ipk expected_sha256 must be 64 hex characters")
			}
			if _, err := hex.DecodeString(asset.ExpectedSHA256); err != nil {
				return fmt.Errorf("verified-ipk expected_sha256 must be 64 hex characters")
			}
			return nil
		}
		if plan.Method == "verified-ipk" {
			if err := validateAsset(catalogVerifiedIPKAsset{
				InstallerURL: plan.InstallerURL, ExpectedSHA256: plan.ExpectedSHA256,
			}); err != nil {
				return err
			}
		} else {
			if len(plan.VerifiedIPKTargets) == 0 {
				return fmt.Errorf("verified-ipk-target requires target assets")
			}
			for target, asset := range plan.VerifiedIPKTargets {
				if !safeCatalogPackageName(target) {
					return fmt.Errorf("unsafe verified-ipk target %q", target)
				}
				if err := validateAsset(asset); err != nil {
					return fmt.Errorf("%s: %w", target, err)
				}
			}
		}
	}
	for _, pkg := range plan.Packages {
		if !safeCatalogPackageName(pkg) {
			return fmt.Errorf("unsafe package name %q", pkg)
		}
	}
	for _, step := range plan.Steps {
		switch step.Type {
		case "opkg-update", "opkg-install", "opkg-upgrade", "opkg-remove", "write-opkg-feed", "write-opkg-feed-arch":
		default:
			return fmt.Errorf("unsupported lifecycle step %q", step.Type)
		}
		for _, pkg := range step.Packages {
			if !safeCatalogPackageName(pkg) {
				return fmt.Errorf("unsafe step package %q", pkg)
			}
		}
		if step.Type == "write-opkg-feed" || step.Type == "write-opkg-feed-arch" {
			if !strings.HasPrefix(step.Path, "/opt/etc/opkg/") || strings.Contains(step.Path, "..") {
				return fmt.Errorf("unsafe opkg feed path %q", step.Path)
			}
			if !strings.HasPrefix(strings.TrimSpace(step.Content), "src/gz ") || !strings.Contains(step.Content, "https://") {
				return fmt.Errorf("invalid opkg feed content")
			}
		}
		if step.Type == "write-opkg-feed-arch" {
			if !strings.Contains(step.Content, "{arch}") {
				return fmt.Errorf("architecture-aware opkg feed requires {arch} template")
			}
			if len(step.Args) == 0 {
				return fmt.Errorf("architecture-aware opkg feed requires supported architectures")
			}
			for _, arch := range step.Args {
				if !safeCatalogPackageName(arch) {
					return fmt.Errorf("unsafe opkg architecture %q", arch)
				}
			}
		}
	}
	return nil
}

func safeCatalogID(value string) bool {
	if value == "" || len(value) > 80 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

func validTrustStatus(status string) bool {
	switch strings.ToLower(status) {
	case "official", "verified", "unverified", "changed", "blocked", "deprecated":
		return true
	default:
		return false
	}
}

func applyCatalogTrustModel(item *catalogItem) {
	if item == nil {
		return
	}

	item.Provenance = catalogProvenance{
		PublisherID:    item.Publisher.ID,
		PublisherURL:   item.Publisher.URL,
		ProjectURL:     item.ProjectURL,
		Source:         item.Source,
		ManifestSource: item.ManifestSource,
		RegistrySource: item.RegistrySource,
	}

	status := strings.ToLower(strings.TrimSpace(item.Trust.Status))
	switch status {
	case "official", "verified":
		item.LifecycleTrust = catalogLifecycleTrust{
			Status: "reviewed",
			Reason: "Metadata was reviewed; executable actions remain governed by the existing RouterForge action policy.",
		}
	case "blocked":
		item.LifecycleTrust = catalogLifecycleTrust{
			Status: "blocked",
			Reason: "Registry trust status is blocked.",
		}
	case "deprecated":
		item.LifecycleTrust = catalogLifecycleTrust{
			Status: "restricted",
			Reason: "Deprecated metadata does not grant lifecycle authority.",
		}
	case "changed":
		item.LifecycleTrust = catalogLifecycleTrust{
			Status: "restricted",
			Reason: "Manifest changed after review; lifecycle authority is not implied.",
		}
	default:
		item.LifecycleTrust = catalogLifecycleTrust{
			Status: "restricted",
			Reason: "Unverified metadata does not grant lifecycle authority.",
		}
	}
}

func ensureBundledRouterForgeModules(snapshot *catalogSnapshot, installed map[string]string, processes map[string]bool, exists func(string) bool) {
	doc, err := parseRouterForgeRegistry(bundledRouterForgeRegistry)
	if err != nil {
		return
	}
	for _, incoming := range doc.Entries {
		if incoming.Kind != "module" || incoming.Publisher.ID != "routerforge" || incoming.ID == "" {
			continue
		}
		if existing := findCatalogItem(snapshot, incoming.ID, "module"); existing != nil {
			// The installed-only Server Module seed must gain the bundled
			// approved package plan even while the remote registry is older.
			if incoming.ID == "server-manager" {
				mergeRegistryCatalogItem(existing, incoming)
				resetCatalogRuntime(existing)
				finalizeCatalogItem(existing, installed, processes, exists)
			}
			continue
		}
		incoming.RegistrySource = "bundled-fallback"
		resetCatalogRuntime(&incoming)
		finalizeCatalogItem(&incoming, installed, processes, exists)
		snapshot.Modules = append(snapshot.Modules, incoming)
	}
}

func betaUpgradeRepairVisible(id string) bool {
	return id != "routerforge-beta-update-repair" || version == "1.1.0~beta.1"
}

func applyRouterForgeRegistry(snapshot *catalogSnapshot, installed map[string]string, processes map[string]bool, exists func(string) bool) {
	ensureBundledRouterForgeModules(snapshot, installed, processes, exists)
	doc, status := routerForgeRegistrySnapshot()
	snapshot.Brand = "RouterForge"
	snapshot.Registry = status

	for i := range snapshot.Modules {
		item := &snapshot.Modules[i]
		if item.Builtin || item.Managed {
			item.Publisher = catalogPublisher{ID: "routerforge", Name: "RouterForge", URL: "https://github.com/Fifth-Ace/routerforge"}
			item.Trust = catalogTrust{Status: "official", ReviewedBy: "routerforge", Note: "Встроенный или официальный модуль RouterForge."}
			item.RegistrySource = "builtin-fallback"
		}
	}
	for i := range snapshot.Integrations {
		item := &snapshot.Integrations[i]
		item.Publisher = catalogPublisher{ID: item.Source, Name: "Upstream project", URL: item.ProjectURL}
		item.Trust = catalogTrust{Status: "unverified", Note: "Legacy catalog entry: manifest ещё не перенесён в RouterForge Registry."}
		item.RegistrySource = "legacy-fallback"
	}

	for _, incoming := range doc.Entries {
		// This remotely delivered recovery entry is for the old Beta 1 UI.
		if !betaUpgradeRepairVisible(incoming.ID) {
			continue
		}
		if incoming.ID == "" {
			continue
		}
		if target := findCatalogItem(snapshot, incoming.ID, incoming.Kind); target != nil {
			mergeRegistryCatalogItem(target, incoming)
			resetCatalogRuntime(target)
			finalizeCatalogItem(target, installed, processes, exists)
			continue
		}
		if incoming.Builtin {
			continue
		}
		incoming.RegistrySource = status.Source
		resetCatalogRuntime(&incoming)
		finalizeCatalogItem(&incoming, installed, processes, exists)
		if incoming.Kind == "module" {
			snapshot.Modules = append(snapshot.Modules, incoming)
		} else {
			snapshot.Integrations = append(snapshot.Integrations, incoming)
		}
	}

	for i := range snapshot.Modules {
		snapshot.Modules[i].Actions = deriveCatalogActions(snapshot.Modules[i])
	}
	for i := range snapshot.Integrations {
		snapshot.Integrations[i].Actions = deriveCatalogActions(snapshot.Integrations[i])
	}

	sort.SliceStable(snapshot.Modules, func(i, j int) bool {
		return moduleOrder(snapshot.Modules[i].ID) < moduleOrder(snapshot.Modules[j].ID)
	})
	sort.SliceStable(snapshot.Integrations, func(i, j int) bool {
		if snapshot.Integrations[i].Category != snapshot.Integrations[j].Category {
			return snapshot.Integrations[i].Category < snapshot.Integrations[j].Category
		}
		return snapshot.Integrations[i].Name < snapshot.Integrations[j].Name
	})
}

func findCatalogItem(snapshot *catalogSnapshot, id, kind string) *catalogItem {
	if kind == "module" {
		for i := range snapshot.Modules {
			if snapshot.Modules[i].ID == id {
				return &snapshot.Modules[i]
			}
		}
		return nil
	}
	for i := range snapshot.Integrations {
		if snapshot.Integrations[i].ID == id {
			return &snapshot.Integrations[i]
		}
	}
	return nil
}

func mergeRegistryCatalogItem(dst *catalogItem, src catalogItem) {
	if src.Name != "" {
		dst.Name = src.Name
	}
	if src.Category != "" {
		dst.Category = src.Category
	}
	if src.Description != "" {
		dst.Description = src.Description
	}
	if src.ProjectURL != "" {
		dst.ProjectURL = src.ProjectURL
	}
	if src.Source != "" {
		dst.Source = src.Source
	}
	if len(src.Capabilities) > 0 {
		dst.Capabilities = append([]string(nil), src.Capabilities...)
	}
	if len(src.Detection.Packages)+len(src.Detection.Services)+len(src.Detection.Paths) > 0 {
		dst.Detection = src.Detection
	}
	if src.Compatibility.Status != "" {
		dst.Compatibility = src.Compatibility
	}
	if len(src.ProcessNames) > 0 {
		dst.ProcessNames = append([]string(nil), src.ProcessNames...)
	}
	if len(src.RunningPaths) > 0 {
		dst.RunningPaths = append([]string(nil), src.RunningPaths...)
	}
	if src.WebRequiresPackage != "" {
		dst.WebRequiresPackage = src.WebRequiresPackage
	}
	if src.VersionSource != "" {
		dst.VersionSource = src.VersionSource
	}
	if len(src.Conflicts) > 0 {
		dst.Conflicts = append([]string(nil), src.Conflicts...)
	}
	if src.Web != nil {
		web := *src.Web
		dst.Web = &web
	}
	if src.WebPort > 0 {
		dst.WebPort = src.WebPort
		dst.WebPortSource = src.WebPortSource
	}
	if src.Install.Method != "" {
		dst.Install = src.Install
	}
	if src.Update.Method != "" {
		dst.Update = src.Update
	}
	if src.Remove.Method != "" {
		dst.Remove = src.Remove
	}
	dst.Publisher = src.Publisher
	dst.Trust = src.Trust
	dst.ManifestID = src.ManifestID
	dst.ManifestSHA256 = src.ManifestSHA256
	dst.ManifestSource = src.ManifestSource
	dst.RegistrySource = src.RegistrySource
	if src.Presentation != nil {
		dst.Presentation = src.Presentation
	}
	dst.PackageAuthoritative = src.PackageAuthoritative
}

func resetCatalogRuntime(item *catalogItem) {
	if item.Builtin {
		return
	}
	item.State = ""
	item.Installed = false
	item.Enabled = false
	item.Version = ""
	item.AvailableVersion = ""
	item.PackageInstalled = false
	item.UpdateAvailable = false
	item.Service = ""
	item.ServiceRunning = false
}

func deriveCatalogActions(item catalogItem) catalogActions {
	if item.Builtin {
		if item.ID == "routerforge-core" && item.UpdateAvailable && executableCatalogPlan(item.Update) {
			return catalogActions{Update: true}
		}
		return catalogActions{Reason: "Built-in RouterForge component."}
	}

	status := strings.ToLower(item.Trust.Status)
	switch status {
	case "blocked":
		return catalogActions{Reason: "Manifest is blocked by RouterForge Registry."}
	case "changed":
		return catalogActions{Reason: "Manifest changed after approval and requires review."}
	case "deprecated":
		return catalogActions{Reason: "Project is marked as deprecated."}
	}

	trusted := status == "official" || status == "verified"
	installAllowed := false
	updateAllowed := false
	removeAllowed := false
	reason := ""

	if trusted {
		installAllowed = !item.Installed && executableCatalogPlan(item.Install)
		updateAllowed = item.Installed && executableCatalogPlan(item.Update)
		removeAllowed = item.Installed && executableCatalogPlan(item.Remove)

		if item.Kind == "integration" && len(item.Detection.Packages) > 0 {
			updateAllowed = updateAllowed && item.UpdateAvailable
		}
		if routerForgePackageForItem(item) != "" {
			installAllowed = installAllowed && item.Release.Version != ""
			updateAllowed = updateAllowed && item.UpdateAvailable
		}
	} else {
		if status != "" && status != "unverified" {
			return catalogActions{Reason: "Manifest trust state does not allow automatic actions."}
		}

		_, installAllowed = unverifiedGitHubReleasePlan(item, "install")
		_, updateAllowed = unverifiedGitHubReleasePlan(item, "update")
		_, removeAllowed = unverifiedGitHubReleasePlan(item, "remove")

		if !installAllowed {
			_, installAllowed = unverifiedDirectOpkgPlan(item, "install")
		}
		if !updateAllowed {
			_, updateAllowed = unverifiedDirectOpkgPlan(item, "update")
		}
		if !removeAllowed {
			_, removeAllowed = unverifiedDirectOpkgPlan(item, "remove")
		}

		if item.UnmanagedGitHub != nil {
			reason = unmanagedGitHubActionReason(item)
		} else {
			reason = "No verified manifest. Direct actions use only packages exposed by configured opkg feeds; upstream scripts are never executed automatically."
		}
	}

	return catalogActions{
		Install: installAllowed,
		Update:  updateAllowed,
		Remove:  removeAllowed,
		Reason:  reason,
	}
}

func unverifiedDirectOpkgPlan(item catalogItem, action string) (catalogInstallPlan, bool) {
	status := strings.ToLower(item.Trust.Status)
	if status != "" && status != "unverified" {
		return catalogInstallPlan{}, false
	}
	if item.Kind != "integration" || len(item.Detection.Packages) != 1 {
		return catalogInstallPlan{}, false
	}

	pkg := strings.ToLower(strings.TrimSpace(item.Detection.Packages[0]))
	if !safeCatalogPackageName(pkg) || pkg == "opkg" || strings.HasPrefix(pkg, "routerforge-") {
		return catalogInstallPlan{}, false
	}

	switch action {
	case "install":
		if item.Installed || item.AvailableVersion == "" {
			return catalogInstallPlan{}, false
		}
	case "update":
		if !item.PackageInstalled || !item.UpdateAvailable || item.AvailableVersion == "" {
			return catalogInstallPlan{}, false
		}
	case "remove":
		if !item.PackageInstalled {
			return catalogInstallPlan{}, false
		}
	default:
		return catalogInstallPlan{}, false
	}

	return catalogInstallPlan{
		Method:   "opkg",
		Packages: []string{pkg},
	}, true
}
func executableCatalogPlan(plan catalogInstallPlan) bool {
	if plan.PreviewOnly {
		return false
	}
	switch plan.Method {
	case "routerforge-release", "opkg", "structured", "official-script", "local-script", "verified-ipk", "verified-ipk-target", "github-release-binary":
		return true
	default:
		return false
	}
}

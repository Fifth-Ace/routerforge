package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/apptransaction"
	"github.com/Fifth-Ace/routerforge/internal/releasetransport"
	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const (
	marketplaceDownloadDir      = "/opt/tmp/routerforge-marketplace"
	marketplaceDownloadMaxBytes = 64 << 20
)

var marketplaceInstallMu sync.Mutex

type catalogActionResult struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Action           string    `json:"action"`
	Packages         []string  `json:"packages"`
	Sources          []string  `json:"sources,omitempty"`
	Installed        bool      `json:"installed"`
	AlreadyInstalled bool      `json:"already_installed,omitempty"`
	Output           string    `json:"output,omitempty"`
	CompletedAt      time.Time `json:"completed_at"`
}

type catalogInstallResult = catalogActionResult

type catalogInstallFailure struct {
	Status  int
	Message string
	Detail  string
}

func (e *catalogInstallFailure) Error() string {
	if e.Detail != "" {
		return e.Message + ": " + e.Detail
	}
	return e.Message
}

func packageManagementEnabled() bool {
	cfg, err := loadAppSourcesConfig()
	if err != nil {
		return false
	}
	return cfg.AllowUnverified &&
		cfg.AgreementVersion == appSourcesAgreementVersion &&
		strings.TrimSpace(cfg.AgreementAccepted) != ""
}

func packageManagementAllowsAction(action string) bool {
	if strings.EqualFold(strings.TrimSpace(action), "remove") {
		return true
	}
	return packageManagementEnabled()
}

func officialRouterForgePackageAction(item catalogItem, action string) bool {
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "install" && action != "update" {
		return false
	}

	plan := catalogPlanForAction(item, action)
	if plan.Method != "routerforge-release" {
		return false
	}

	if item.ID != "routerforge-core" {
		if strings.ToLower(strings.TrimSpace(item.Trust.Status)) != "official" ||
			strings.ToLower(strings.TrimSpace(item.Publisher.ID)) != "routerforge" {
			return false
		}
	}

	pkg := routerForgePackageForItem(item)
	release := item.Release
	if pkg == "" || release.Package != pkg || release.Version == "" ||
		release.Asset == "" || release.SHA256 == "" || !validRouterForgeReleaseURL(release.URL) {
		return false
	}
	return true
}

func packageManagementAllowsCatalogAction(item catalogItem, action string) bool {
	return packageManagementAllowsAction(action) || officialRouterForgePackageAction(item, action)
}

func catalogItemByID(id string) (catalogItem, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return catalogItem{}, false
	}
	snapshot := readCatalog()
	for _, item := range snapshot.Modules {
		if item.ID == id {
			return item, true
		}
	}
	for _, item := range snapshot.Integrations {
		if item.ID == id {
			return item, true
		}
	}
	return catalogItem{}, false
}

func catalogModuleByID(id string) (catalogItem, bool) {
	item, ok := catalogItemByID(id)
	return item, ok && item.Kind == "module"
}

func safeCatalogPackageName(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '-', r == '+', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}

func opkgExecutable() (string, error) {
	if info, err := os.Stat("/opt/bin/opkg"); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
		return "/opt/bin/opkg", nil
	}
	path, err := exec.LookPath("opkg")
	if err != nil {
		return "", fmt.Errorf("opkg not found")
	}
	return path, nil
}

func installCatalogModuleTest(ctx context.Context, id string) (catalogInstallResult, error) {
	return runCatalogModuleAction(ctx, id, "install", "")
}

func runCatalogModuleAction(ctx context.Context, id, action, confirmation string) (catalogActionResult, error) {
	return runCatalogModuleActionWithLogger(ctx, id, action, confirmation, nil)
}

func runCatalogModuleActionWithLogger(ctx context.Context, id, action, confirmation string, emit func(string)) (catalogActionResult, error) {
	marketplaceInstallMu.Lock()
	defer marketplaceInstallMu.Unlock()
	leaseRelease, leaseErr := acquireCorePackageMutation()
	if leaseErr != nil {
		return catalogActionResult{}, &catalogInstallFailure{Status: coreMutationHTTPStatus(leaseErr), Message: "package mutation admission denied", Detail: leaseErr.Error()}
	}
	defer leaseRelease()

	action = strings.TrimSpace(strings.ToLower(action))
	if action != "install" && action != "update" && action != "remove" {
		return catalogActionResult{}, &catalogInstallFailure{Status: 400, Message: "unsupported catalog action"}
	}

	item, ok := catalogItemByID(id)
	if !ok {
		return catalogActionResult{}, &catalogInstallFailure{Status: 404, Message: "catalog item not found"}
	}
	if coreLegacyOfficialUpdateBlocked(item, action) {
		return catalogActionResult{}, &catalogInstallFailure{Status: 409, Message: "official update uses App Center background update; reload the page"}
	}
	if !packageManagementAllowsCatalogAction(item, action) {
		return catalogActionResult{}, &catalogInstallFailure{
			Status:  403,
			Message: "RouterForge package management is disabled",
			Detail:  "accept the current App Center risk agreement to install or update packages",
		}
	}
	if !catalogActionAllowed(item, action) {
		reason := item.Actions.Reason
		if reason == "" {
			reason = "lifecycle action is not approved or not declared"
		}
		return catalogActionResult{}, &catalogInstallFailure{Status: 403, Message: "catalog action is not allowed", Detail: reason}
	}
	if action == "remove" && confirmation != item.Name {
		return catalogActionResult{}, &catalogInstallFailure{Status: 400, Message: "typed removal confirmation does not match item name"}
	}

	plan := catalogPlanForAction(item, action)
	result := catalogActionResult{
		ID: item.ID, Name: item.Name, Action: action,
		Packages: append([]string(nil), plan.Packages...),
	}
	if len(result.Packages) == 0 {
		result.Packages = append([]string(nil), item.Detection.Packages...)
	}

	log := &catalogActionLog{emit: emit}
	var err error
	planStarted := time.Now()
	switch plan.Method {
	case "routerforge-release":
		err = runRouterForgeReleasePlan(ctx, item, action, plan, &result, log)
	case "opkg":
		err = runDirectOpkgPlan(ctx, action, plan, &result, log)
	case "structured":
		err = runStructuredCatalogPlan(ctx, item, action, plan, &result, log)
	case "official-script":
		err = runOfficialScriptPlan(ctx, item, action, plan, &result, log)
	case "local-script":
		err = runLocalScriptPlan(ctx, item, action, plan, &result, log)
	case "verified-ipk", "verified-ipk-target":
		err = runVerifiedIPKPlan(ctx, action, plan, &result, log)
	case "github-release-binary":
		err = runUnmanagedGitHubReleasePlan(ctx, item, action, plan, &result, log)
	default:
		err = fmt.Errorf("unsupported executable lifecycle method %q", plan.Method)
	}
	log.EmitLine(fmt.Sprintf("RF_APP_CENTER_PHASE: lifecycle elapsed_ms=%d ok=%t", time.Since(planStarted).Milliseconds(), err == nil))
	if err != nil {
		result.Output = truncateCatalogInstallOutput(log.String(), 16000)
		return result, &catalogInstallFailure{Status: 500, Message: action + " failed", Detail: truncateCatalogInstallOutput(err.Error(), 4000)}
	}

	refreshStarted := time.Now()
	invalidateEntwareCatalog()
	refreshCatalog()
	log.EmitLine(fmt.Sprintf("RF_APP_CENTER_PHASE: catalog_refresh elapsed_ms=%d", time.Since(refreshStarted).Milliseconds()))
	updated, found := catalogItemByID(id)
	result.Installed = found && updated.Installed
	result.Output = truncateCatalogInstallOutput(log.String(), 16000)
	result.CompletedAt = time.Now()
	if failure := validateCatalogActionCompletion(item, updated, found, action); failure != nil {
		return result, failure
	}
	return result, nil
}

func validateCatalogActionCompletion(item, updated catalogItem, found bool, action string) *catalogInstallFailure {
	installed := found && updated.Installed
	if action == "remove" {
		if installed {
			return &catalogInstallFailure{Status: 500, Message: "lifecycle completed but catalog still reports item as installed"}
		}
		return nil
	}
	if !installed {
		return &catalogInstallFailure{Status: 500, Message: "lifecycle completed but catalog still reports item as not installed"}
	}
	if action == "update" || action == "install" {
		expected := strings.TrimSpace(item.Release.Version)
		if expected == "" && item.Kind == "integration" {
			expected = strings.TrimSpace(item.AvailableVersion)
		}
		actual := strings.TrimSpace(updated.Version)
		if expected != "" && actual != expected {
			if actual == "" {
				actual = "<unknown>"
			}
			return &catalogInstallFailure{
				Status:  500,
				Message: "update completed but installed version does not match release",
				Detail:  fmt.Sprintf("expected %s, got %s", expected, actual),
			}
		}
	}
	return nil
}

func catalogActionAllowed(item catalogItem, action string) bool {
	switch action {
	case "install":
		return item.Actions.Install
	case "update":
		return item.Actions.Update
	case "remove":
		return item.Actions.Remove
	default:
		return false
	}
}

func catalogPlanForAction(item catalogItem, action string) catalogInstallPlan {
	var plan catalogInstallPlan
	switch action {
	case "install":
		plan = item.Install
	case "update":
		plan = item.Update
	case "remove":
		plan = item.Remove
	}

	status := strings.ToLower(item.Trust.Status)
	if (status == "official" || status == "verified") && executableCatalogPlan(plan) {
		return plan
	}
	if fallback, ok := unverifiedGitHubReleasePlan(item, action); ok {
		return fallback
	}
	if fallback, ok := unverifiedDirectOpkgPlan(item, action); ok {
		return fallback
	}
	return plan
}

func routerForgeReleaseArgs(action, pkg, local, channel, catalogVersion, targetVersion, current string) ([]string, error) {
	if current == "" {
		return routerForgeIPKOpkgArgs(action, pkg, local), nil
	}
	if action == "update" && current != catalogVersion {
		return nil, fmt.Errorf("installed release version changed: %s", pkg)
	}
	force, err := apptransaction.ReleaseUpgradeDecision(channel, current, targetVersion)
	if err != nil {
		return nil, err
	}
	if current == targetVersion {
		return nil, nil
	}
	return apptransaction.ReleaseInstallArgs(force, local), nil
}

func runRouterForgeReleasePlan(ctx context.Context, item catalogItem, action string, plan catalogInstallPlan, result *catalogActionResult, log *catalogActionLog) error {
	if action == "remove" {
		return fmt.Errorf("routerforge-release does not implement remove")
	}
	release := item.Release
	if release.Version == "" || release.Package == "" || release.Asset == "" || release.SHA256 == "" || release.URL == "" {
		return fmt.Errorf("release index has no executable release for %s", item.ID)
	}
	if len(plan.Packages) > 0 {
		matched := false
		for _, pkg := range plan.Packages {
			if pkg == release.Package {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("release package %s is not declared by lifecycle plan", release.Package)
		}
	}

	opkg, err := opkgExecutable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(marketplaceDownloadDir, 0755); err != nil {
		return err
	}

	var (
		local     string
		actual    string
		sourceURL string
	)
	var downloadErrors []string
	for _, candidateURL := range routerForgeReleaseDownloadURLs(release) {
		started := time.Now()
		log.EmitLine("RF_APP_CENTER_DOWNLOAD: source=" + candidateURL)
		local, actual, err = downloadVerifiedAsset(ctx, candidateURL, release.Asset, release.SHA256, release.SizeBytes)
		log.EmitLine(fmt.Sprintf("RF_APP_CENTER_PHASE: download_verify elapsed_ms=%d ok=%t", time.Since(started).Milliseconds(), err == nil))
		if err == nil {
			sourceURL = candidateURL
			break
		}
		downloadErrors = append(downloadErrors, candidateURL+": "+err.Error())
	}
	if sourceURL == "" {
		return fmt.Errorf("verified RouterForge download failed: %s", strings.Join(downloadErrors, "; "))
	}
	defer os.Remove(local)

	result.Packages = []string{release.Package}
	result.Sources = append(result.Sources, "routerforge-"+release.Channel+":"+sourceURL+"#sha256="+actual)

	current := readInstalledPackages()[release.Package]
	args, err := routerForgeReleaseArgs(action, release.Package, local, release.Channel, item.Version, release.Version, current)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return nil
	}
	if err := prepareLegacyServerManagerUpgrade(release.Package, args); err != nil {
		return err
	}
	opkgStarted := time.Now()
	output, runErr := runCommandStreaming(ctx, opkg, args, log.EmitLine)
	log.EmitLine(fmt.Sprintf("RF_APP_CENTER_PHASE: opkg elapsed_ms=%d ok=%t", time.Since(opkgStarted).Milliseconds(), runErr == nil))
	if runErr != nil {
		return fmt.Errorf("opkg %s: %s", action, strings.TrimSpace(string(output)))
	}
	return nil
}

func runDirectOpkgPlan(ctx context.Context, action string, plan catalogInstallPlan, result *catalogActionResult, log *catalogActionLog) error {
	opkg, err := opkgExecutable()
	if err != nil {
		return err
	}
	if len(plan.Packages) == 0 {
		return fmt.Errorf("opkg lifecycle has no packages")
	}

	var verb string
	switch action {
	case "install":
		verb = "install"
	case "update":
		verb = "upgrade"
	case "remove":
		verb = "remove"
	default:
		return fmt.Errorf("unsupported opkg action %q", action)
	}
	args := append([]string{verb}, plan.Packages...)
	output, runErr := runCommandStreaming(ctx, opkg, args, log.EmitLine)
	result.Sources = append(result.Sources, "opkg:"+strings.Join(plan.Packages, ","))
	if runErr != nil {
		return fmt.Errorf("opkg %s: %s", action, strings.TrimSpace(string(output)))
	}
	return nil
}

func runStructuredCatalogPlan(ctx context.Context, item catalogItem, action string, plan catalogInstallPlan, result *catalogActionResult, log *catalogActionLog) error {
	if len(plan.Steps) == 0 {
		return fmt.Errorf("structured lifecycle has no steps")
	}
	if item.ID == "nfqws2" && action == "install" {
		installed := readInstalledPackages()
		if _, legacy := installed["nfqws-keenetic"]; legacy {
			return fmt.Errorf("official nfqws2 instructions require legacy nfqws-keenetic to be removed before installation")
		}
	}

	opkg, err := opkgExecutable()
	if err != nil {
		return err
	}
	for _, step := range plan.Steps {
		stepErr := executeStructuredStep(ctx, opkg, step, log)
		if stepErr != nil && !step.IgnoreFailure {
			return stepErr
		}
		if stepErr != nil {
			fmt.Fprintf(log, "[ignored] %v\n", stepErr)
		}
	}
	result.Sources = append(result.Sources, "verified-manifest:"+item.ManifestSHA256)
	return nil
}

func writeStructuredOpkgFeed(path, content string, log *catalogActionLog) error {
	if !strings.HasPrefix(path, "/opt/etc/opkg/") || strings.Contains(path, "..") {
		return fmt.Errorf("unsafe opkg feed path")
	}
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, "src/gz ") || !strings.Contains(content, "https://") {
		return fmt.Errorf("invalid opkg feed content")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if err := safety.WriteFileAtomic(path, []byte(content+"\n"), 0644); err != nil {
		return err
	}
	fmt.Fprintf(log, "$ write %s\n%s\n", path, content)
	return nil
}

func architectureAwareFeedContent(opkgOutput, template string, supported []string) (string, error) {
	allowed := make(map[string]bool, len(supported))
	for _, arch := range supported {
		if !safeCatalogPackageName(arch) {
			return "", fmt.Errorf("unsafe opkg architecture %q", arch)
		}
		allowed[arch] = true
	}

	var lines []string
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(opkgOutput))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		arch := fields[1]
		if !allowed[arch] || seen[arch] {
			continue
		}
		seen[arch] = true
		lines = append(lines, strings.ReplaceAll(template, "{arch}", arch))
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", fmt.Errorf("no supported opkg architecture found")
	}
	return strings.Join(lines, "\n"), nil
}

func executeStructuredStep(ctx context.Context, opkg string, step catalogLifecycleStep, log *catalogActionLog) error {
	switch step.Type {
	case "write-opkg-feed":
		return writeStructuredOpkgFeed(step.Path, step.Content, log)
	case "write-opkg-feed-arch":
		if !strings.Contains(step.Content, "{arch}") || len(step.Args) == 0 {
			return fmt.Errorf("invalid architecture-aware opkg feed")
		}
		output, err := runCommandStreaming(ctx, opkg, []string{"print-architecture"}, log.EmitLine)
		if err != nil {
			return fmt.Errorf("opkg print-architecture: %s", strings.TrimSpace(output))
		}
		content, err := architectureAwareFeedContent(output, step.Content, step.Args)
		if err != nil {
			return err
		}
		return writeStructuredOpkgFeed(step.Path, content, log)
	case "opkg-update":
		return runOpkgStep(ctx, opkg, []string{"update"}, log)
	case "opkg-install", "opkg-upgrade", "opkg-remove":
		verb := strings.TrimPrefix(step.Type, "opkg-")
		args := []string{verb}
		for _, arg := range step.Args {
			if arg != "--autoremove" {
				return fmt.Errorf("unsupported opkg argument %q", arg)
			}
			args = append(args, arg)
		}
		for _, pkg := range step.Packages {
			if !safeCatalogPackageName(pkg) {
				return fmt.Errorf("unsafe package name %q", pkg)
			}
			args = append(args, pkg)
		}
		return runOpkgStep(ctx, opkg, args, log)
	default:
		return fmt.Errorf("unsupported structured step %q", step.Type)
	}
}

func runOpkgStep(ctx context.Context, opkg string, args []string, log *catalogActionLog) error {
	output, err := runCommandStreaming(ctx, opkg, args, log.EmitLine)
	if err != nil {
		return fmt.Errorf("opkg %s: %s", strings.Join(args, " "), strings.TrimSpace(string(output)))
	}
	return nil
}

func expandAssetTemplate(template, pkg, runtimeVersion string) string {
	if template == "" {
		template = "{package}_{version}_aarch64-3.10.ipk"
	}
	if !safeCatalogPackageName(pkg) || runtimeVersion == "" || strings.Contains(runtimeVersion, "/") || strings.Contains(runtimeVersion, "..") {
		return ""
	}
	value := strings.ReplaceAll(template, "{package}", pkg)
	value = strings.ReplaceAll(value, "{version}", runtimeVersion)
	if strings.Contains(value, "/") || strings.Contains(value, "..") || !strings.HasSuffix(value, ".ipk") {
		return ""
	}
	return value
}

func fetchChecksumList(ctx context.Context, url string) (map[string]string, error) {
	data, err := fetchSmallHTTPS(ctx, url, 1<<20)
	if err != nil {
		return nil, err
	}
	return parseChecksumList(string(data))
}

func parseChecksumList(value string) (map[string]string, error) {
	out := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(value))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || len(fields[0]) != 64 {
			continue
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		if strings.Contains(name, "/") || strings.Contains(name, "..") {
			continue
		}
		out[name] = strings.ToLower(fields[0])
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("checksum list contains no usable entries")
	}
	return out, nil
}

func fetchSmallHTTPS(ctx context.Context, url string, maxBytes int64) ([]byte, error) {
	if !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("HTTPS required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RouterForge/"+version)
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response too large")
	}
	return data, nil
}

func downloadVerifiedAsset(ctx context.Context, url, asset, expected string, expectedSize uint64) (string, string, error) {
	if (!validRouterForgeReleaseURL(url) && !releasetransport.IsMirror(url)) || !strings.HasSuffix(url, "/"+asset) {
		return "", "", fmt.Errorf("unapproved RouterForge release asset URL")
	}
	if err := os.MkdirAll(marketplaceDownloadDir, 0755); err != nil {
		return "", "", err
	}
	path := filepath.Join(marketplaceDownloadDir, asset)
	atomicFile, err := safety.NewAtomicFile(marketplaceDownloadDir, "."+asset+".tmp-*")
	if err != nil {
		return "", "", err
	}
	defer atomicFile.Cleanup()
	file := atomicFile.File()
	if err := file.Chmod(0600); err != nil {
		return "", "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "RouterForge/"+version)
	client := releasetransport.Client(65 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("download %s: HTTP %d", asset, resp.StatusCode)
	}

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, marketplaceDownloadMaxBytes+1))
	if err != nil {
		return "", "", err
	}
	if expectedSize > 0 && uint64(written) != expectedSize {
		return "", "", fmt.Errorf("download %s size mismatch", asset)
	}
	if written > marketplaceDownloadMaxBytes {
		return "", "", fmt.Errorf("download %s exceeds size limit", asset)
	}
	if err := atomicFile.Sync(); err != nil {
		return "", "", err
	}
	if err := atomicFile.Close(); err != nil {
		return "", "", err
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		return "", actual, fmt.Errorf("SHA256 mismatch for %s", asset)
	}
	if err := atomicFile.Publish(path); err != nil {
		return "", actual, err
	}
	return path, actual, nil
}

func validVerifiedIPKURL(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "https://github.com/") ||
		!strings.Contains(value, "/releases/download/") ||
		!strings.HasSuffix(strings.ToLower(value), ".ipk") ||
		strings.ContainsAny(value, "?#") {
		return false
	}
	return true
}

func verifyExpectedSHA256(expected string, data []byte) (string, error) {
	digest := sha256.Sum256(data)
	actual := hex.EncodeToString(digest[:])
	if !strings.EqualFold(strings.TrimSpace(expected), actual) {
		return actual, fmt.Errorf("SHA256 mismatch: expected %s, got %s", expected, actual)
	}
	return actual, nil
}

func resolveVerifiedIPKPlan(plan catalogInstallPlan, target string) (catalogInstallPlan, error) {
	if plan.Method != "verified-ipk-target" {
		return plan, nil
	}
	target = strings.TrimSpace(target)
	asset, ok := plan.VerifiedIPKTargets[target]
	if !ok {
		return catalogInstallPlan{}, fmt.Errorf("no verified IPK asset for target %q", target)
	}
	resolved := plan
	resolved.Method = "verified-ipk"
	resolved.InstallerURL = asset.InstallerURL
	resolved.ExpectedSHA256 = asset.ExpectedSHA256
	return resolved, nil
}

func runVerifiedIPKPlan(
	ctx context.Context,
	action string,
	plan catalogInstallPlan,
	result *catalogActionResult,
	log *catalogActionLog,
) error {
	if action != "install" && action != "update" {
		return fmt.Errorf("verified-ipk does not implement %q", action)
	}
	resolved, err := resolveVerifiedIPKPlan(plan, normalizedReleaseTarget())
	if err != nil {
		return err
	}
	plan = resolved
	if len(plan.Packages) != 1 {
		return fmt.Errorf("verified-ipk requires exactly one package")
	}
	if !validVerifiedIPKURL(plan.InstallerURL) {
		return fmt.Errorf("verified-ipk URL must be an immutable GitHub Release .ipk asset")
	}

	data, err := fetchSmallHTTPS(ctx, plan.InstallerURL, marketplaceDownloadMaxBytes)
	if err != nil {
		return err
	}
	actual, err := verifyExpectedSHA256(plan.ExpectedSHA256, data)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(marketplaceDownloadDir, 0755); err != nil {
		return err
	}
	name := filepath.Base(plan.InstallerURL)
	if name == "." || name == "/" || !strings.HasSuffix(strings.ToLower(name), ".ipk") {
		return fmt.Errorf("invalid verified-ipk asset name")
	}
	local := filepath.Join(marketplaceDownloadDir, name)
	if err := safety.WriteFileAtomic(local, data, 0600); err != nil {
		return err
	}
	defer os.Remove(local)

	opkg, err := opkgExecutable()
	if err != nil {
		return err
	}
	args := routerForgeIPKOpkgArgs(action, plan.Packages[0], local)
	output, runErr := runCommandStreaming(ctx, opkg, args, log.EmitLine)
	result.Sources = append(result.Sources, plan.InstallerURL+"#sha256="+actual)
	if runErr != nil {
		return fmt.Errorf("opkg %s verified IPK: %s", action, strings.TrimSpace(string(output)))
	}
	return nil
}

func truncateCatalogInstallOutput(value string, max int) string {
	value = strings.TrimSpace(value)
	if max < 1 || len(value) <= max {
		return value
	}
	return value[:max] + "\n… output truncated …"
}

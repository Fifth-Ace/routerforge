package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestParseRouterForgeReleaseIndex(t *testing.T) {
	old := releaseChannel
	releaseChannel = "beta"
	defer func() { releaseChannel = old }()

	doc := routerForgeReleaseIndex{
		SchemaVersion: 1,
		Channel:       "beta",
		Components: []catalogRelease{
			{
				Package: "routerforge-network",
				Version: "0.5.1-beta",
				Asset:   "routerforge-network_0.5.1-beta_aarch64-3.10.ipk",
				SHA256:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				URL:     "https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-beta/routerforge-network_0.5.1-beta_aarch64-3.10.ipk",
			},
		},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseRouterForgeReleaseIndex(data)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Components[0].Version != "0.5.1-beta" {
		t.Fatalf("unexpected release: %#v", parsed.Components[0])
	}
}

func TestParseRouterForgeReleaseIndexAcceptsRenamedRepository(t *testing.T) {
	old := releaseChannel
	releaseChannel = "beta"
	defer func() { releaseChannel = old }()

	doc := routerForgeReleaseIndex{
		SchemaVersion: 1,
		Channel:       "beta",
		Components: []catalogRelease{
			{
				Package:      "routerforge-core",
				Version:      "0.3.2-beta",
				Asset:        "routerforge-core_0.3.2-beta_aarch64-3.10.ipk",
				SHA256:       "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				URL:          "https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-beta/routerforge-core_0.3.2-beta_aarch64-3.10.ipk",
				CanonicalURL: "https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/routerforge-core_0.3.2-beta_aarch64-3.10.ipk",
			},
		},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseRouterForgeReleaseIndex(data); err != nil {
		t.Fatal(err)
	}

	urls := routerForgeReleaseDownloadURLs(doc.Components[0])
	if len(urls) != 2 {
		t.Fatalf("unexpected download URL candidates: %#v", urls)
	}
	if urls[0] != doc.Components[0].CanonicalURL || urls[1] != "https://git.fifthace.ru/FifthAce/routerforge/releases/download/routerforge-beta/"+doc.Components[0].Asset {
		t.Fatalf("canonical repository is not preferred: %#v", urls)
	}
}

func TestParseRouterForgeReleaseIndexRejectsForeignRepository(t *testing.T) {
	old := releaseChannel
	releaseChannel = "beta"
	defer func() { releaseChannel = old }()

	doc := routerForgeReleaseIndex{
		SchemaVersion: 1,
		Channel:       "beta",
		Components: []catalogRelease{
			{
				Package: "routerforge-core",
				Version: "0.3.2-beta",
				Asset:   "routerforge-core_0.3.2-beta_aarch64-3.10.ipk",
				SHA256:  "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
				URL:     "https://github.com/example/routerforge/releases/download/routerforge-beta/routerforge-core_0.3.2-beta_aarch64-3.10.ipk",
			},
		},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseRouterForgeReleaseIndex(data); err == nil {
		t.Fatal("foreign release repository was accepted")
	}
}

func TestCoreCanExposeIndependentUpdate(t *testing.T) {
	item := catalogItem{
		ID:              "routerforge-core",
		Builtin:         true,
		Installed:       true,
		Version:         "0.3.0-beta",
		UpdateAvailable: true,
		Update: catalogInstallPlan{
			Method:   "routerforge-release",
			Packages: []string{"routerforge-core"},
		},
	}
	actions := deriveCatalogActions(item)
	if !actions.Update || actions.Install || actions.Remove {
		t.Fatalf("unexpected core actions: %#v", actions)
	}
}

func TestRouterForgeReleaseIndexAssetNameByTarget(t *testing.T) {
	oldChannel := releaseChannel
	oldTarget := releaseTarget

	defer func() {
		releaseChannel = oldChannel
		releaseTarget = oldTarget
	}()

	releaseChannel = "beta"

	cases := []struct {
		target string
		want   string
	}{
		{
			target: "aarch64-3.10",
			want:   "routerforge-beta-index.json",
		},
		{
			target: "mips-3.4",
			want:   "routerforge-beta-index-mips-3.4.json",
		},
		{
			target: "mipsel-3.4",
			want:   "routerforge-beta-index-mipsel-3.4.json",
		},
	}

	for _, tc := range cases {
		releaseTarget = tc.target

		if got := routerForgeReleaseIndexAssetName(); got != tc.want {
			t.Fatalf(
				"target %s: index asset %q, want %q",
				tc.target,
				got,
				tc.want,
			)
		}
	}
}

func TestRouterForgeReleaseIndexURLUsesTargetAsset(t *testing.T) {
	oldChannel := releaseChannel
	oldTarget := releaseTarget

	defer func() {
		releaseChannel = oldChannel
		releaseTarget = oldTarget
	}()

	releaseChannel = "beta"
	releaseTarget = "mips-3.4"

	want := "routerforge-beta-index-mips-3.4.json"

	for _, url := range routerForgeReleaseIndexURLs() {
		if !strings.HasSuffix(url, "/"+want) {
			t.Fatalf("unexpected MIPS release index URL: %q", url)
		}
	}
}

func TestParseRouterForgeReleaseIndexRejectsWrongTarget(t *testing.T) {
	oldChannel := releaseChannel
	oldTarget := releaseTarget

	defer func() {
		releaseChannel = oldChannel
		releaseTarget = oldTarget
	}()

	releaseChannel = "beta"
	releaseTarget = "mips-3.4"

	doc := routerForgeReleaseIndex{
		SchemaVersion: 1,
		Channel:       "beta",
		Target:        "mipsel-3.4",
		Components:    []catalogRelease{},
	}

	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parseRouterForgeReleaseIndex(data); err == nil {
		t.Fatal("release index for wrong target was accepted")
	}
}

func TestNormalizedReleaseTargetFailsClosedUnknown(t *testing.T) {
	oldTarget := releaseTarget
	oldGOARCH := releaseRuntimeGOARCH
	defer func() {
		releaseTarget = oldTarget
		releaseRuntimeGOARCH = oldGOARCH
	}()

	releaseTarget = ""
	releaseRuntimeGOARCH = "riscv64"
	if got := normalizedReleaseTarget(); got != "" {
		t.Fatalf("unknown runtime architecture selected target %q", got)
	}
}

func TestReleaseTargetMappingByRuntimeArchitecture(t *testing.T) {
	oldTarget := releaseTarget
	oldGOARCH := releaseRuntimeGOARCH
	defer func() {
		releaseTarget = oldTarget
		releaseRuntimeGOARCH = oldGOARCH
	}()

	releaseTarget = ""
	cases := map[string]string{
		"arm64":  "aarch64-3.10",
		"mips":   "mips-3.4",
		"mipsle": "mipsel-3.4",
	}
	for goarch, want := range cases {
		releaseRuntimeGOARCH = goarch
		if got := normalizedReleaseTarget(); got != want {
			t.Fatalf("%s: target %q, want %q", goarch, got, want)
		}
	}
}

func TestReleaseChannelSupportMatrix(t *testing.T) {
	cases := []struct {
		channel string
		target  string
		want    bool
	}{
		{"dev", "aarch64-3.10", true},
		{"dev", "mips-3.4", false},
		{"dev", "mipsel-3.4", false},
		{"beta", "aarch64-3.10", true},
		{"beta", "mips-3.4", true},
		{"beta", "mipsel-3.4", true},
		{"stable", "aarch64-3.10", true},
		{"stable", "mips-3.4", true},
		{"stable", "mipsel-3.4", true},
		{"dev", "", false},
		{"beta", "", false},
	}
	for _, tc := range cases {
		if got := releaseChannelSupported(tc.channel, tc.target); got != tc.want {
			t.Fatalf("%s/%s: supported=%v, want %v", tc.channel, tc.target, got, tc.want)
		}
	}
}

func TestDefaultReleaseChannelRecognizesDevBuild(t *testing.T) {
	oldVersion := version
	defer func() { version = oldVersion }()

	for _, value := range []string{"dev", "0.7.0-dev", "0.7.0-dev.86ca9d0"} {
		version = value
		if got := defaultReleaseChannel(); got != "dev" {
			t.Fatalf("version %q selected channel %q, want dev", value, got)
		}
	}
}

func TestApplyRouterForgeReleasePlanMetadataUsesActiveChannel(t *testing.T) {
	plan := catalogInstallPlan{
		Method:        "routerforge-release",
		Repository:    "routerforge-beta",
		RepositoryURL: "https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-beta",
		ChecksumURL:   "https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-beta/routerforge-beta-SHA256SUMS",
	}
	release := catalogRelease{
		Channel: "stable",
		Package: "routerforge-dns",
	}

	applyRouterForgeReleasePlanMetadata(&plan, release, "aarch64-3.10")

	if plan.Repository != "routerforge-stable" {
		t.Fatalf("repository=%q, want routerforge-stable", plan.Repository)
	}
	wantBase := "https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-stable"
	if plan.RepositoryURL != wantBase {
		t.Fatalf("repository_url=%q, want %q", plan.RepositoryURL, wantBase)
	}
	if plan.ChecksumURL != wantBase+"/routerforge-stable-SHA256SUMS" {
		t.Fatalf("checksum_url=%q", plan.ChecksumURL)
	}
	if plan.AssetTemplate != "{package}_{version}_aarch64-3.10.ipk" {
		t.Fatalf("asset_template=%q", plan.AssetTemplate)
	}
}

func TestW4DevFullTransport(t *testing.T) {
	if os.Getenv("RF_TRANSITION_SIDE") != "new" {
		t.Skip("actual Dev publication artifacts required")
	}
	oldChannel, oldTarget := releaseChannel, releaseTarget
	defer func() { releaseChannel, releaseTarget = oldChannel, oldTarget }()
	releaseChannel, releaseTarget = "dev", "aarch64-3.10"
	read := func(key string) []byte {
		b, e := os.ReadFile(os.Getenv(key))
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	full := read("RF_TRANSITION_FULL")
	legacy := read("RF_TRANSITION_BRIDGE")
	if _, e := parseRouterForgeReleaseTransportIndex(full); e != nil {
		t.Fatal(e)
	}
	if _, e := parseRouterForgeReleaseTransportIndex(legacy); e == nil {
		t.Fatal("legacy index accepted as full")
	}
	var d routerForgeReleaseIndex
	if e := json.Unmarshal(full, &d); e != nil {
		t.Fatal(e)
	}
	d.Components[0].Package = "routerforge-unknown"
	b, e := json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = parseRouterForgeReleaseTransportIndex(b); e == nil {
		t.Fatal("unknown full package accepted")
	}
	t.Log("FULL DEV TRANSPORT / EXACT PACKAGE SET: PASS")
}

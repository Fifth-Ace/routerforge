//go:build linux

package main

import (
	"strings"
	"testing"
)

// The candidate planner must work with independently versioned packages after
// an explicit channel transition from either 1.0.0 or the rolling Dev train.
// This is catalog/plan acceptance, not a physical router or OPKG execution.
func TestBetaMixedVersionTransactionPreview(t *testing.T) {
	for _, target := range []string{"aarch64-3.10", "mips-3.4", "mipsel-3.4"} {
		for _, prior := range []string{"1.0.0", "1~dev.r1551.66e6c2f3d506", "1.1.0~beta.1"} {
			req, doc, status, items := coreTransactionFixture()
			doc.Channel = "beta"
			doc.Target = target
			status.Channel = "beta"
			status.Target = target
			server := items[0]
			server.ID = "server-manager"
			server.Detection = catalogDetection{Packages: []string{"routerforge-server-manager"}}
			server.Update = catalogInstallPlan{Method: "routerforge-release", Packages: []string{"routerforge-server-manager"}}
			server.Release.Package = "routerforge-server-manager"
			items = append(items, server)
			doc.Components = append(doc.Components, server.Release)
			req.Packages = nil
			for i := range items {
				r := &items[i].Release
				r.Channel = "beta"
				r.Architecture = target
				r.Version = "1.1.0~beta.2"
				if r.Package == "routerforge-dns" || r.Package == "routerforge-profiling" {
					r.Version = "1.0.1~beta.2"
				}
				r.Asset = r.Package + "_" + strings.ReplaceAll(r.Version, "~", "-") + "_" + target + ".ipk"
				r.URL = "https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-beta/" + r.Asset
				r.CanonicalURL = "https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/" + r.Asset
				items[i].Version = prior
				if prior == "1.1.0~beta.1" && (r.Package == "routerforge-dns" || r.Package == "routerforge-profiling") {
					items[i].Version = "1.0.1~beta.1"
				}
				doc.Components[i] = *r
				req.Packages = append(req.Packages, r.Package)
			}
			p, e := buildCoreTransactionPreview("beta", req, doc, status, items)
			if e != nil || len(p.Plan.Packages) != 12 || p.Plan.Packages[11].Name != "routerforge-core" || p.Plan.Packages[10].Name != "routerforge-profiling" {
				t.Fatal(target, prior, p, e)
			}
			items[len(items)-1].Installed = false
			_, rows := coreTransactionEligibleSelection(doc, status, items)
			if len(rows) != 11 {
				t.Fatal("optional absent module selected", rows)
			}
		}
	}
}

func TestBetaDefaultReleaseChannel(t *testing.T) {
	old := version
	defer func() { version = old }()
	for _, v := range []string{"1.1.0~beta.1", "1.1.0-beta.1"} {
		version = v
		if defaultReleaseChannel() != "beta" {
			t.Fatal(v, defaultReleaseChannel())
		}
	}
	version = "1~dev.r1551.66e6c2f3d506"
	if defaultReleaseChannel() != "dev" {
		t.Fatal(defaultReleaseChannel())
	}
}

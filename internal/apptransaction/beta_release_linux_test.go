//go:build linux

package apptransaction

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Fifth-Ace/routerforge/internal/releasetransport"
)

func betaIndexFixture(target string) releaseIndex {
	x := fullIndexFixture()
	x.Channel = "beta"
	x.Target = target
	for i := range x.Components {
		r := &x.Components[i]
		r.Version = "1.1.0~beta.1"
		if r.Package == "routerforge-dns" || r.Package == "routerforge-profiling" {
			r.Version = "1.0.1~beta.1"
		}
		r.Architecture = target
		r.Asset = r.Package + "_" + strings.ReplaceAll(r.Version, "~", "-") + "_" + target + ".ipk"
		r.URL = releasetransport.LegacyBase + "routerforge-beta/" + r.Asset
		r.CanonicalURL = releasetransport.GitHubBase + "routerforge-beta/" + r.Asset
	}
	return x
}

func TestBetaIndependentVersionsAndCoreLast(t *testing.T) {
	for _, target := range []string{"aarch64-3.10", "mips-3.4", "mipsel-3.4"} {
		t.Run(target, func(t *testing.T) {
			x := betaIndexFixture(target)
			selected := []string{"routerforge-core", "routerforge-profiling", "routerforge-dns", "routerforge-server-manager"}
			p, e := FreezeReleasePlan(encodeIndex(t, x), "beta", x.Commit, "beta", target, selected)
			if e != nil {
				t.Fatal(e)
			}
			if len(p.Packages) != 4 || p.Packages[0].Name != "routerforge-dns" || p.Packages[0].Version != "1.0.1~beta.1" || p.Packages[2].Name != "routerforge-profiling" || p.Packages[3].Name != "routerforge-core" {
				t.Fatal(p)
			}
			for _, mode := range []string{"missing", "foreign", "wrong-target", "bad-version", "wrong-tag", "duplicate"} {
				bad := betaIndexFixture(target)
				switch mode {
				case "missing":
					bad.Components = bad.Components[:11]
				case "foreign":
					bad.Components[0].CanonicalURL = "https://example.invalid/" + bad.Components[0].Asset
				case "wrong-target":
					bad.Components[0].Architecture = "other"
				case "bad-version":
					bad.Components[0].Version = "1.0.1~beta.bad"
				case "wrong-tag":
					bad.Components[0].CanonicalURL = releasetransport.GitHubBase + "routerforge-dev/" + bad.Components[0].Asset
				case "duplicate":
					bad.Components[0] = bad.Components[1]
				}
				if _, e = FreezeReleasePlan(encodeIndex(t, bad), "beta", bad.Commit, "beta", target, selected); e == nil {
					t.Fatal("accepted", mode)
				}
			}
			if _, e = FreezeDevPlan(encodeIndex(t, x), "beta", x.Commit, selected); e == nil {
				t.Fatal("Dev accepted Beta")
			}
		})
	}
}

func TestBetaVersionUpgradeTransitions(t *testing.T) {
	for _, x := range []struct {
		old, next string
		ok        bool
	}{
		{"1.0.0", "1.0.1~beta.1", true},
		{"1~dev.r1551.66e6c2f3d506", "1.0.1~beta.1", true},
		{"0.15.0~beta.6", "1.1.0~beta.1", true},
		{"1.1.0~beta.1", "1.1.0~beta.2", true},
		{"1.1.0~beta.1", "1.1.0", true},
		{"1.1.0", "1.1.0~beta.1", false},
		{"1.1.0~beta.2", "1.1.0~beta.1", false},
		{"1.1.0~beta.1", "1.0.1~beta.2", false},
		{"1.0.0", "0.15.0~beta.7", false},
		{"1.0.0", "1~dev.r1552.aaaaaaaaaaaa", false},
		{"1.0.0", "1.1.0~beta.01", false},
		{"1.0.0~evil.1", "1.1.0~beta.1", false},
	} {
		if got := ValidateReleaseUpgrade("beta", x.old, x.next) == nil; got != x.ok {
			t.Fatalf("%s -> %s: %v", x.old, x.next, got)
		}
	}
	if ValidateReleaseUpgrade("dev", "1.0.0", "1~dev.r1551.66e6c2f3d506") == nil {
		t.Fatal("Dev guard weakened")
	}
	if ValidateReleaseUpgrade("stable", "1.0.0", "1.1.0") == nil {
		t.Fatal("Stable worker activated")
	}
	for arch, target := range map[string]string{"arm64": "aarch64-3.10", "mips": "mips-3.4", "mipsle": "mipsel-3.4"} {
		if !WorkerBuildMatches("1.1.0~beta.1", arch, "beta", target) || WorkerBuildMatches("1.1.0~beta.1", arch, "dev", target) {
			t.Fatal(arch)
		}
		if !WorkerBuildSupported("1.0.0", arch) {
			t.Fatal("Stable worker unavailable")
		}
	}
	p := Package{Name: "routerforge-dns", Version: "1.0.1~beta.1"}
	for _, target := range []string{"aarch64-3.10", "mips-3.4", "mipsel-3.4"} {
		raw := opkgStatus(p, "1.0.0", "install user installed", target)
		if v, e := installedReleaseVersion(raw, p.Name, target); e != nil || v != "1.0.0" {
			t.Fatal(target, v, e)
		}
		if _, e := installedReleaseVersion(raw, p.Name, "foreign"); e == nil {
			t.Fatal("wrong architecture accepted")
		}
	}
}

func TestBetaMirrorStagingExactBytes(t *testing.T) {
	data := []byte("verified beta package")
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	p := Package{Name: "routerforge-dns", Version: "1.0.1~beta.1", SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Asset: "routerforge-dns_1.0.1-beta.1_mipsel-3.4.ipk", Size: int64(len(data))}
	plan := Plan{ID: "beta", Channel: "beta", Target: "mipsel-3.4", Commit: strings.Repeat("a", 40), Packages: []Package{p}}
	a, e := NewStaging(dir, plan)
	if e != nil {
		t.Fatal(e)
	}
	var seen []string
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.URL.String())
		if len(seen) == 1 {
			return fixtureResponse(nil, 503), nil
		}
		return fixtureResponse(data, 200), nil
	})
	if e = a.Prepare(context.Background(), p); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(seen, releasetransport.Candidates("routerforge-beta", p.Asset)) {
		t.Fatal(seen)
	}
	f, e := a.OpenVerified(p)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}

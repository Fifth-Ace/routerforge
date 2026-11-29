//go:build linux

package apptransaction

import (
	"strings"
	"testing"
)

func TestServerManagerDevIndexCompatibility(t *testing.T) {
	x := indexFixture()
	if _, e := FreezeDevPlan(encodeIndex(t, x), "old", x.Commit, []string{"routerforge-core"}); e != nil {
		t.Fatal(e)
	}
	extra := x.Components[0]
	extra.Package = "routerforge-server-manager"
	extra.Asset = extra.Package + "_" + strings.ReplaceAll(extra.Version, "~", "-") + "_" + x.Target + ".ipk"
	extra.URL = legacyReleaseBase + extra.Asset
	extra.CanonicalURL = releaseBase + extra.Asset
	x.Components = append(x.Components, extra)
	if _, e := FreezeDevPlan(encodeIndex(t, x), "new", x.Commit, []string{"routerforge-core"}); e != nil {
		t.Fatal(e)
	}
	if _, e := FreezeDevPlan(encodeIndex(t, x), "new", x.Commit, []string{extra.Package}); e != nil {
		t.Fatal(e)
	}
	// Eleven rows with an existing official member replaced by the new member
	// must not be accepted. This is not a generic 11-or-12 count check.
	x.Components = x.Components[1:]
	if _, e := FreezeDevPlan(encodeIndex(t, x), "bad", x.Commit, []string{extra.Package}); e == nil {
		t.Fatal("missing legacy package accepted")
	}
	if official[extra.Package] {
		t.Fatal("hardware admission expanded without acceptance")
	}
}

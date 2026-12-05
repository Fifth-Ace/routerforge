//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestCoreBetaToDevTransitionBindsInstalledVersions(t *testing.T) {
	req, doc, status, items := coreTransactionFixture()
	for i := range items {
		items[i].Version = "1.1.0~beta.1"
		if items[i].ID == "profiling" {
			items[i].Version = "1.0.1~beta.1"
		}
	}
	preview, err := buildCoreTransactionPreview(strings.Repeat("1", 32), req, doc, status, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Plan.DowngradeFrom) != len(req.Packages) || preview.Plan.DowngradeFrom["routerforge-profiling"] != "1.0.1~beta.1" || preview.Plan.Packages[len(preview.Plan.Packages)-1].Name != "routerforge-core" {
		t.Fatal(preview.Plan)
	}
	start := appTransactionStartRequest{ID: preview.Plan.ID, ExpectedCommit: req.ExpectedCommit, Packages: req.Packages, PlanSHA256: preview.PlanSHA256, Confirm: "EXECUTE:" + preview.PlanSHA256}
	if _, err = confirmedTransactionPlan(start, doc, status, items); err != nil {
		t.Fatal(err)
	}
	items[0].Version = "1.1.0~beta.2"
	if _, err = confirmedTransactionPlan(start, doc, status, items); err == nil {
		t.Fatal("transition source drift accepted")
	}
}

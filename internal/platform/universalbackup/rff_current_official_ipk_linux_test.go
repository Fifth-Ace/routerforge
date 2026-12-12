//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Fifth-Ace/routerforge/internal/apptransaction"
)

// Private acceptance: official BASE IPKs on the actual RFF. The unpublished
// candidate's own IPKs and native hardware activation are separate gates.
// Only the known local native OPKG and freshly built gzip worker execute.
func TestCurrentOfficialIPKOnRealRFF(t *testing.T) {
	indexPath := os.Getenv("RF_CURRENT_OFFICIAL_INDEX")
	if indexPath == "" {
		t.Skip("official IPKs supplied by private acceptance")
	}
	if os.Geteuid() != 0 {
		t.Fatal("root required")
	}
	ctx := context.Background()
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := apptransaction.FreezeDevPlan(raw, "recovery-control", "c038f9e6a92ec13d216486d041dce08683085c9f", []string{"routerforge-core", "routerforge-admin"})
	if err != nil {
		t.Fatal(err)
	}
	openVerified := func(p apptransaction.Package) (*os.File, error) {
		f, e := os.Open(filepath.Join(filepath.Dir(indexPath), p.Asset))
		if e != nil {
			return nil, e
		}
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(f, p.Size+1))
		if e != nil || n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
			f.Close()
			return nil, ErrRestorePlan
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			f.Close()
			return nil, e
		}
		return f, nil
	}
	root := t.TempDir()
	for _, d := range []string{"etc/init.d", "bin", "tmp"} {
		if err = os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	// Model the native ext4 recovery directory, not an ordinary public directory.
	if err = os.Mkdir(filepath.Join(root, "lost+found"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "etc/init.d/rc.unslung"), []byte("#!/bin/sh\n# original fixture\n"), 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "bin/original-marker")
	if err = os.WriteFile(marker, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	live, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	archive, err := os.Open(os.Getenv("RF_CURRENT_REAL_RFF"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	opkg, err := os.Open(os.Getenv("RF_CURRENT_NATIVE_OPKG"))
	if err != nil {
		t.Fatal(err)
	}
	defer opkg.Close()
	worker, err := os.Open(os.Getenv("RF_CURRENT_TEST_WORKER"))
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	key := bytes.Repeat([]byte{0x9a}, 32)
	stable := func() error {
		raw, e := os.ReadFile(marker)
		if e != nil {
			return e
		}
		if string(raw) != "original" {
			return ErrRestorePlan
		}
		return nil
	}
	digest := os.Getenv("RF_CURRENT_REAL_RFF_SHA256")
	if !currentHexDigest(digest) {
		t.Fatal("expected exact RFF SHA256")
	}
	result, err := stageCurrentRFF(ctx, live, archive, "", key, stable, nil)
	if err != nil || result.SHA256 != digest {
		t.Fatal("RFF stage", err)
	}
	t.Logf("verified real RFF digest; entries=%d", result.Entries)
	l, err := currentSwapOpenLayout(live)
	if err != nil {
		t.Fatal(err)
	}
	err = currentInstallControlPackages(ctx, l, key, digest, plan, worker, opkg, openVerified, stable)
	if err != nil {
		l.close()
		t.Fatal("official IPK preparation", err)
	}
	t.Log("OFFICIAL IPK PREPARATION: PASS / THIRD-PARTY INVENTORY RETAINED")
	var ownerChanges []currentStartupOwnerChange
	if err = currentSwapLoad(l.work, currentStartupOwnerReceipt, key, &ownerChanges); err != nil {
		l.close()
		t.Fatal("startup owner receipt", err)
	}
	t.Logf("STARTUP OWNERSHIP NORMALIZATION: PASS / %d file(s)", len(ownerChanges))
	for _, change := range ownerChanges {
		t.Logf("  %q UID %d -> 0 (GID %d retained)", change.Path, change.PreviousUID, change.GID)
	}
	scripts, err := currentServiceInventory(l, l.stage)
	l.close()
	if err != nil {
		t.Fatal("staged services", err)
	}
	t.Logf("staged native startup scripts: %d", len(scripts))
	for _, script := range scripts {
		t.Logf("  startup: %q / standard rc.func=%t", script.Name, script.Standard)
	}
	if _, err = sealCurrentRFFFrom(ctx, live, key, currentControlReadyReceipt); err != nil {
		t.Fatal("seal", err)
	}
	if err = verifyCurrentRFFContent(ctx, live, key, digest, false); err != nil {
		t.Fatal("prepared read-back", err)
	}
	if err = stable(); err != nil {
		t.Fatal(err)
	}
	t.Log("OFFICIAL BASE IPKS / ACTUAL RFF / PREPARED READ-BACK: PASS")
}

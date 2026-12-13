package main

import (
	"encoding/json"
	"fmt"
	"github.com/Fifth-Ace/routerforge/internal/platform/configvault"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAdminConfigVaultArtifactIDStable(t *testing.T) {
	a := adminConfigVaultArtifactID("dns/resolvers.json")
	b := adminConfigVaultArtifactID(filepath.Join("dns", "resolvers.json"))
	if a != b {
		t.Fatalf("artifact id must be separator-stable: %q != %q", a, b)
	}
	if a == adminConfigVaultArtifactID("dns/other.json") {
		t.Fatal("different paths must not share artifact id")
	}
}

func TestSHA256RegularFileRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config")
	if err := os.WriteFile(target, []byte("ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := sha256RegularFile(link); err == nil {
		t.Fatal("symlink must be rejected")
	}
}

func TestSHA256RegularFileStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("routerforge\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := sha256RegularFile(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sha256RegularFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || len(first) != 64 {
		t.Fatalf("unexpected checksum: %q %q", first, second)
	}
}

func TestAdminConfigVaultOverviewAndCaptureMoreThan128Files(t *testing.T) {
	root := t.TempDir()
	managed := filepath.Join(root, "managed")
	if err := os.Mkdir(managed, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(managed, "logging.json")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := configvault.New(configvault.Options{Root: filepath.Join(root, "vault"), AllowedRoots: []string{managed}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.Capture(configvault.CaptureRequest{Component: "admin", Artifacts: []configvault.ArtifactSpec{{ID: "logging", Path: file}}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 128; i++ {
		if err := os.WriteFile(filepath.Join(managed, fmt.Sprintf("extra-%03d", i)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows, specs, err := discoverAdminConfigVaultArtifactsAt(managed)
	if err != nil || len(rows) != 129 || len(specs) != 129 {
		t.Fatalf("expected 129 managed files, got %d/%d: %v", len(rows), len(specs), err)
	}
	captured, err := store.Capture(configvault.CaptureRequest{Component: "admin", Artifacts: specs, NoPrune: true})
	if err != nil || len(captured.Artifacts) != 129 {
		t.Fatalf("capture of 129 files: %d: %v", len(captured.Artifacts), err)
	}
	if err := validateAdminConfigVaultRestoreContent(store, managed, captured); err != nil {
		t.Fatalf("restore validation of 129 files: %v", err)
	}
	if backupOnly, err := adminMaintenanceNeedsBackupOnly(managed); err != nil || backupOnly {
		t.Fatalf("129 small files must not require backup-only restore: %v / %v", backupOnly, err)
	}
	rec := httptest.NewRecorder()
	writeAdminConfigVaultOverview(rec, store, managed)
	var response struct {
		CaptureAvailable bool                   `json:"capture_available"`
		InventoryError   string                 `json:"inventory_error"`
		Snapshots        []configvault.Manifest `json:"snapshots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || !response.CaptureAvailable || response.InventoryError != "" || len(response.Snapshots) != 2 {
		t.Fatalf("unexpected overview %d %s", rec.Code, rec.Body.String())
	}
	// A genuine inventory error must still leave previous snapshots visible.
	rec = httptest.NewRecorder()
	writeAdminConfigVaultOverview(rec, store, file)
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || response.CaptureAvailable || response.InventoryError == "" || len(response.Snapshots) != 2 {
		t.Fatalf("inventory failure hid snapshots: %d %s", rec.Code, rec.Body.String())
	}
	found := false
	for _, s := range response.Snapshots {
		found = found || s.ID == snapshot.ID
	}
	if !found {
		t.Fatal("previous snapshot missing")
	}
}

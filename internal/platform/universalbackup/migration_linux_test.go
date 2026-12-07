//go:build linux

package universalbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func migrationRecord(name, version, arch, status string) string {
	return "Package: " + name + "\nVersion: " + version + "\nArchitecture: " + arch + "\nStatus: install user " + status + "\nDescription: fixture\n continuation\n\n"
}
func migrationDB(t *testing.T, s Store, data string) string {
	t.Helper()
	p := filepath.Join(s.Root, "lib/opkg/status")
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestMigrationVerifiedArchive(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		t.Run(map[bool]string{true: "encrypted", false: "plain"}[encrypted], func(t *testing.T) {
			ctx := context.Background()
			source, _ := fixture(t)
			dest, _ := fixture(t)
			original := migrationRecord("match", "1.0", "all", "installed") + migrationRecord("diff", "1.0", "aarch64-3.10", "installed") + migrationRecord("arch", "2.0", "mipsel-3.4", "installed") + migrationRecord("absent", "3.0", "all", "installed") + migrationRecord("unknown", "1.0", "", "installed") + migrationRecord("old", "1.0", "all", "config-files")
			migrationDB(t, source, original)
			live := migrationDB(t, dest, migrationRecord("match", "1.0", "all", "installed")+migrationRecord("diff", "2.0", "aarch64-3.10", "installed")+migrationRecord("arch", "2.0", "aarch64-3.10", "installed")+migrationRecord("unknown", "1.0", "all", "installed")+migrationRecord("new", "4.0", "all", "installed"))
			var r Result
			var e error
			key := ""
			if encrypted {
				key = testKey
				r, e = source.CaptureRouterEncrypted(ctx, []string{source.Root}, key, func(context.Context) ([]byte, error) { return []byte(nativeFixture), nil }, nil)
			} else {
				r, e = source.Capture(ctx, []string{source.Root}, nil)
			}
			if e != nil {
				t.Fatal(e)
			}
			f, e := source.Open(r.Archive.Name)
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			imported, e := dest.ImportReader(ctx, r.Archive.Name, key, f, nil)
			if e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(live)
			if e != nil {
				t.Fatal(e)
			}
			verified, m, report, e := dest.InspectMigration(ctx, imported.Archive.Name, key)
			if e != nil {
				t.Fatal(e)
			}
			s := report.Summary
			if verified.SHA256 != r.SHA256 || len(m.Entries) == 0 || s.SourceInventory != "available" || s.TargetInventory != "available" || !s.RootIncluded || s.RunningConfig != encrypted || s.SourcePackages != 5 || s.TargetPackages != 5 || s.Matched != 1 || s.Missing != 1 || s.VersionDifferent != 1 || s.ArchitectureDifferent != 1 || s.ArchitectureUnknown != 1 || s.TargetOnly != 1 || len(report.Rows) != 6 {
				t.Fatalf("unexpected: %+v %+v", s, report.Rows)
			}
			after, e := os.ReadFile(live)
			if e != nil || string(before) != string(after) {
				t.Fatal("live mutated", e)
			}
			migrationDB(t, dest, migrationRecord("match", "1.0", "all", "unpacked"))
			_, _, report, e = dest.InspectMigration(ctx, imported.Archive.Name, key)
			if e != nil || report.Summary.Unknown != 5 || report.Summary.TargetPending != 1 || report.Summary.Missing != 0 {
				t.Fatal(report, e)
			}
			if encrypted {
				_, _, report, e = dest.InspectMigration(ctx, imported.Archive.Name, strings.Repeat("cd", 32))
				if !errors.Is(e, ErrEncryption) || len(report.Rows) != 0 {
					t.Fatal(report, e)
				}
			}
			if e = os.Remove(live); e != nil {
				t.Fatal(e)
			}
			_, _, report, e = dest.InspectMigration(ctx, imported.Archive.Name, key)
			if e != nil || report.Summary.TargetInventory != "unavailable" || report.Summary.Unknown != 5 {
				t.Fatal(report, e)
			}
		})
	}
}
func TestMigrationMissingOrInvalidInventory(t *testing.T) {
	ctx := context.Background()
	s, p := fixture(t)
	migrationDB(t, s, migrationRecord("x", "1.0", "all", "installed"))
	for _, tc := range []struct {
		data, state string
		paths       []string
	}{{"", "absent", []string{p}}, {"garbage\n", "invalid", []string{s.Root}}, {migrationRecord("x", "1", "all", "installed") + migrationRecord("x", "2", "all", "installed"), "invalid", []string{s.Root}}, {strings.Repeat("a", migrationStatusLimit+1), "invalid", []string{s.Root}}} {
		if tc.data != "" {
			migrationDB(t, s, tc.data)
		}
		r, e := s.Capture(ctx, tc.paths, nil)
		if e != nil {
			t.Fatal(e)
		}
		_, _, report, e := s.InspectMigration(ctx, r.Archive.Name, "")
		if e != nil || report.Summary.SourceInventory != tc.state || len(report.Rows) != 0 {
			t.Fatal(report, e)
		}
	}
}
func TestMigrationParserBounds(t *testing.T) {
	for _, data := range []string{"", "Package: x\nStatus: install user installed\n", "Package: x\nVersion: 1\nStatus: install user surprise\n", migrationRecord("bad/name", "1", "all", "installed"), migrationRecord("x", "1\x00", "all", "installed"), migrationRecord("x", "1", "all", "installed") + "Package: y\nPackage: z\nStatus: install user installed\n"} {
		if _, e := parseMigrationStatus(strings.NewReader(data)); e == nil {
			t.Fatal("accepted invalid metadata")
		}
	}
}

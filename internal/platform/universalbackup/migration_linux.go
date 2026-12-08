//go:build linux

package universalbackup

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const migrationStatusPath = "opt/lib/opkg/status"
const migrationStatusLimit = 2 << 20
const migrationPackageLimit = 1024

var migrationToken = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+._:~=-]{0,127}$`)

type migrationPackage struct{ name, version, architecture string }
type migrationInventory struct {
	packages []migrationPackage
	pending  int
}

// The status file is evidence, not a package installation script. Reject an
// ambiguous inventory instead of silently turning an invalid row into absence.
// A valid inventory may contain non-installed records and unknown architecture.
func parseMigrationStatus(r io.Reader) (migrationInventory, error) {
	var out migrationInventory
	// Historical non-installed stanzas can coexist with a current package.
	// Count every stanza against the bound, but reject ambiguous active states.
	active := map[string]bool{}
	records := 0
	fields := map[string]string{}
	stanza := false
	flush := func() error {
		if !stanza {
			return nil
		}
		name, version, arch := fields["Package"], fields["Version"], fields["Architecture"]
		status := strings.Fields(fields["Status"])
		if !packageName.MatchString(name) || len(status) != 3 || records >= migrationPackageLimit {
			return ErrSource
		}
		records++
		if status[2] != "not-installed" && status[2] != "config-files" {
			if active[name] {
				return ErrSource
			}
			active[name] = true
		}
		switch status[2] {
		case "installed":
			if !migrationToken.MatchString(version) || (arch != "" && !migrationToken.MatchString(arch)) {
				return ErrSource
			}
			out.packages = append(out.packages, migrationPackage{name, version, arch})
		case "not-installed", "config-files":
		case "unpacked", "half-installed", "half-configured", "post-inst-failed", "removal-failed":
			out.pending++
		default:
			return ErrSource
		}
		fields = map[string]string{}
		stanza = false
		return nil
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 64<<10)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			if e := flush(); e != nil {
				return migrationInventory{}, e
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if !stanza {
				return migrationInventory{}, ErrSource
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || k == "" {
			return migrationInventory{}, ErrSource
		}
		stanza = true
		switch k {
		case "Package", "Version", "Architecture", "Status":
			if _, exists := fields[k]; exists {
				return migrationInventory{}, ErrSource
			}
			fields[k] = strings.TrimSpace(v)
		}
	}
	if e := sc.Err(); e != nil {
		return migrationInventory{}, e
	}
	if e := flush(); e != nil {
		return migrationInventory{}, e
	}
	if records == 0 {
		return migrationInventory{}, ErrSource
	}
	sort.Slice(out.packages, func(i, j int) bool { return out.packages[i].name < out.packages[j].name })
	return out, nil
}

func (s Store) migrationTarget(ctx context.Context) (migrationInventory, error) {
	f, e := selected(s.Root, filepath.Join(s.Root, "lib/opkg/status"))
	if e != nil {
		return migrationInventory{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > migrationStatusLimit {
		return migrationInventory{}, ErrSource
	}
	r, e := os.Open(fdPath(f))
	if e != nil {
		return migrationInventory{}, e
	}
	defer r.Close()
	limited := &io.LimitedReader{R: contextReader{ctx, r}, N: st.Size()}
	inv, e := parseMigrationStatus(limited)
	if e != nil {
		return migrationInventory{}, e
	}
	after, e := f.Stat()
	if e != nil || !same(st, after) || limited.N != 0 {
		return migrationInventory{}, ErrSource
	}
	current, e := selected(s.Root, filepath.Join(s.Root, "lib/opkg/status"))
	if e != nil {
		return migrationInventory{}, e
	}
	defer current.Close()
	now, e := current.Stat()
	if e != nil || !same(st, now) {
		return migrationInventory{}, ErrSource
	}
	return inv, nil
}

// A report describes only verified archive contents and the target's observed
// package database. It cannot certify hardware/ABI, ownership, or bootability.
type MigrationSummary struct {
	ObservedAt            time.Time `json:"observed_at"`
	SourceInventory       string    `json:"source_inventory"`
	TargetInventory       string    `json:"target_inventory"`
	RootIncluded          bool      `json:"root_included"`
	RunningConfig         bool      `json:"running_config"`
	StartupConfigSupplied bool      `json:"startup_config_supplied"`
	SourcePackages        int       `json:"source_packages"`
	TargetPackages        int       `json:"target_packages"`
	SourcePending         int       `json:"source_pending"`
	TargetPending         int       `json:"target_pending"`
	Matched               int       `json:"matched"`
	Missing               int       `json:"missing"`
	VersionDifferent      int       `json:"version_different"`
	ArchitectureDifferent int       `json:"architecture_different"`
	ArchitectureUnknown   int       `json:"architecture_unknown"`
	Unknown               int       `json:"unknown"`
	TargetOnly            int       `json:"target_only"`
	Skipped               int       `json:"skipped"`
	Excluded              int       `json:"excluded"`
}
type MigrationRow struct {
	Name               string `json:"name"`
	SourceVersion      string `json:"source_version,omitempty"`
	SourceArchitecture string `json:"source_architecture,omitempty"`
	TargetVersion      string `json:"target_version,omitempty"`
	TargetArchitecture string `json:"target_architecture,omitempty"`
	State              string `json:"state"`
}
type MigrationReport struct {
	Summary MigrationSummary
	Rows    []MigrationRow
}

// InspectMigration shares the archive verification pass: no second archive
// read, no decrypted file persisted, and no package commands or mutations.
func (s Store) InspectMigration(ctx context.Context, name, key string) (Result, Manifest, MigrationReport, error) {
	f, e := s.Open(name)
	if e != nil {
		return Result{}, Manifest{}, MigrationReport{}, e
	}
	defer f.Close()
	var src migrationInventory
	sourceState := "absent"
	visit := func(entry Entry, r io.Reader) error {
		if entry.Path != migrationStatusPath {
			return nil
		}
		sourceState = "invalid"
		if !entry.Directory && entry.Size > 0 && entry.Size <= migrationStatusLimit && r != nil {
			inv, err := parseMigrationStatus(r)
			if err == nil {
				src = inv
				sourceState = "available"
			}
		}
		// The verifier drains and hashes any unread bytes, even on parse errors.
		return nil
	}
	result, m, e := inspectFile(ctx, f, name, key, visit)
	if e != nil {
		if ctx.Err() != nil {
			e = ctx.Err()
		} else if Encrypted(name) {
			e = ErrEncryption
		}
		return Result{}, Manifest{}, MigrationReport{}, e
	}
	if e = validateTree(m); e != nil {
		return Result{}, Manifest{}, MigrationReport{}, e
	}
	summary := MigrationSummary{SourceInventory: sourceState, TargetInventory: "unavailable", SourcePackages: len(src.packages), SourcePending: src.pending, Skipped: m.Skipped, Excluded: m.Excluded}
	for _, entry := range m.Entries {
		if entry.Path == "opt" && entry.Directory {
			summary.RootIncluded = true
		}
		if entry.Path == NativeConfigPath {
			summary.RunningConfig = true
		}
		if entry.Path == NativeStartupConfigPath {
			summary.StartupConfigSupplied = true
		}
	}
	var dst migrationInventory
	if sourceState == "available" {
		if d, err := s.migrationTarget(ctx); err == nil {
			dst = d
			summary.TargetInventory = "available"
			summary.TargetPackages = len(dst.packages)
			summary.TargetPending = dst.pending
		}
	}
	if e = ctx.Err(); e != nil {
		return Result{}, Manifest{}, MigrationReport{}, e
	}
	rows := []MigrationRow{}
	current := make(map[string]migrationPackage, len(dst.packages))
	for _, p := range dst.packages {
		current[p.name] = p
	}
	for _, p := range src.packages {
		row := MigrationRow{Name: p.name, SourceVersion: p.version, SourceArchitecture: p.architecture, State: "unknown"}
		q, ok := current[p.name]
		if summary.TargetInventory != "available" || dst.pending > 0 {
			summary.Unknown++
		} else if !ok {
			row.State = "missing"
			summary.Missing++
		} else {
			row.TargetVersion = q.version
			row.TargetArchitecture = q.architecture
			if p.architecture != "" && q.architecture != "" && p.architecture != q.architecture {
				row.State = "architecture_different"
				summary.ArchitectureDifferent++
			} else if p.version != q.version {
				row.State = "version_different"
				summary.VersionDifferent++
			} else if p.architecture == "" || q.architecture == "" {
				row.State = "architecture_unknown"
				summary.ArchitectureUnknown++
			} else {
				row.State = "matched"
				summary.Matched++
			}
		}
		delete(current, p.name)
		rows = append(rows, row)
	}
	if sourceState == "available" && src.pending == 0 && summary.TargetInventory == "available" && dst.pending == 0 {
		for _, p := range current {
			rows = append(rows, MigrationRow{Name: p.name, TargetVersion: p.version, TargetArchitecture: p.architecture, State: "target_only"})
			summary.TargetOnly++
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	summary.ObservedAt = time.Now().UTC()
	return result, m, MigrationReport{summary, rows}, nil
}

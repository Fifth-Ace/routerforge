//go:build linux

package universalbackup

import (
	"archive/tar"
	"bufio"
	"context"
	"fmt"
	"io"
	"path"
	"strings"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

// ReplacementPreview describes the offline restoration contract, not boot or
// application consistency. Presence flags only report archive entries.
type ReplacementPreview struct {
	Archive           FullResult           `json:"archive"`
	Initrc            bool                 `json:"initrc_present"`
	RCUnslung         bool                 `json:"rc_unslung_present"`
	PackageDB         bool                 `json:"package_db_present"`
	Opkg              bool                 `json:"opkg_present"`
	RecreateTmp       bool                 `json:"recreate_tmp"`
	RuntimeSockets    int                  `json:"runtime_sockets"`
	RuntimePIDFiles   int                  `json:"runtime_pid_files"`
	PrivilegedEntries int                  `json:"privileged_entries"`
	BlockerCount      int                  `json:"blocker_count"`
	Blockers          []ReplacementBlocker `json:"blockers,omitempty"`
}

// A bounded metadata report contains no file contents or key material.
type ReplacementBlocker struct {
	Path   string `json:"path"`
	Mode   string `json:"mode"`
	Type   byte   `json:"type"`
	Reason string `json:"reason"`
}

// Full backup records a socket as a zero-length omission, never as file
// content. Only known runtime namespaces are accepted in replacement mode.
// A normal zero-length file with the same name must still be restored.
func replacementRuntimeSocket(h *tar.Header) bool {
	if h.PAXRecords["RF.omit"] != "socket" || h.Typeflag != tar.TypeReg || h.Size != 0 || h.Linkname != "" || len(h.Name) > 4096 || path.Clean(h.Name) != h.Name {
		return false
	}
	if !(strings.HasPrefix(h.Name, "opt/var/run/") || strings.HasPrefix(h.Name, "opt/run/")) || strings.HasSuffix(h.Name, "/") {
		return false
	}
	attrs, err := workerAttributes(h)
	return err == nil && len(attrs) == 0 && len(h.Xattrs) == 0
}

func replacementRuntimePID(h *tar.Header) bool {
	if h.PAXRecords["RF.omit"] != "runtime-pid" || h.Typeflag != tar.TypeReg || h.Size != 0 || h.Linkname != "" || len(h.Name) > 4096 || path.Clean(h.Name) != h.Name {
		return false
	}
	if !(strings.HasPrefix(h.Name, "opt/var/run/") || strings.HasPrefix(h.Name, "opt/run/")) || !strings.HasSuffix(path.Base(h.Name), ".pid") {
		return false
	}
	attrs, err := workerAttributes(h)
	return err == nil && len(attrs) == 0 && len(h.Xattrs) == 0
}

func replacementEntry(h *tar.Header) (bool, error) {
	if replacementRuntimeSocket(h) || replacementRuntimePID(h) {
		return false, nil
	}
	keep, err := workerEntryWithPrivileges(h, true)
	if err != nil {
		return false, err
	}
	if strings.HasPrefix(h.Name, "opt/lost+found/") {
		return false, ErrOffline
	}
	if !keep {
		return false, nil
	}
	if strings.HasPrefix(h.Name, "opt/.rff-recovery-") || strings.HasPrefix(h.Name, "opt/rff-restored-") {
		return false, ErrOffline
	}
	if h.Name == "opt" || h.Name == "opt/lost+found" {
		attrs, e := workerAttributes(h)
		if e != nil || len(attrs) != 0 || h.Typeflag != tar.TypeDir {
			return false, ErrOffline
		}
		if h.Name == "opt/lost+found" && (h.Mode != 0700 || h.Uid != 0 || h.Gid != 0) {
			return false, ErrOffline
		}
	}
	return true, nil
}

// InspectRFFReplacement fully authenticates and validates an RFF before a
// replacement target is selected. No files are created or extracted.
func InspectRFFReplacement(ctx context.Context, archive, digest, key string, progress fb.Progress) (ReplacementPreview, error) {
	var out ReplacementPreview
	if digest != "" && !validDigest(digest) {
		return out, ErrRestorePlan
	}
	f, err := workerArchive(archive)
	if err != nil {
		return out, err
	}
	defer f.Close()
	format, _, err := readRFFHeader(bufio.NewReader(f))
	if err != nil {
		return out, err
	}
	if format.Encrypted && !ValidKey(key) {
		return out, ErrEncryption
	}
	if !format.Encrypted {
		key = ""
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return out, err
	}
	b, err := fullBudget()
	if err != nil {
		return out, err
	}
	root := false
	r, err := inspectRFF(ctx, f, key, b, progress, func(h *tar.Header) (io.WriteCloser, error) {
		keep, e := replacementEntry(h)
		if e != nil {
			out.BlockerCount++
			if len(out.Blockers) < 64 {
				out.Blockers = append(out.Blockers, ReplacementBlocker{h.Name, fmt.Sprintf("%04o", h.Mode), h.Typeflag, e.Error()})
			}
			// Read and validate the rest of the archive; no extraction.
			return nil, nil
		}
		if keep && h.Mode&06000 != 0 {
			out.PrivilegedEntries++
		}
		if !keep {
			if replacementRuntimeSocket(h) {
				out.RuntimeSockets++
			}
			if replacementRuntimePID(h) {
				out.RuntimePIDFiles++
			}
			if h.Name == "opt/tmp" {
				out.RecreateTmp = true
			}
			return nil, nil
		}
		switch h.Name {
		case "opt":
			root = true
		case "opt/initrc":
			out.Initrc = true
		case "opt/etc/init.d/rc.unslung":
			out.RCUnslung = true
		case "opt/lib/opkg/status":
			out.PackageDB = true
		case "opt/bin/opkg":
			out.Opkg = true
		}
		return nil, nil
	})
	if err != nil {
		return ReplacementPreview{}, err
	}
	if digest != "" && r.SHA256 != digest {
		return ReplacementPreview{}, fmt.Errorf("archive identity: %w", ErrRestorePlan)
	}
	out.Archive = r
	if out.BlockerCount != 0 || !root {
		return out, fmt.Errorf("replacement metadata blockers=%d: %w", out.BlockerCount, ErrOffline)
	}
	return out, nil
}

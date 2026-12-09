//go:build linux

package universalbackup

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const fullPreviewLimit = 100
const fullStageLimit = 4

type RFFEntry struct {
	Path string
	Size int64
	Kind string
}

type RFFPreview struct {
	Sample      []RFFEntry
	Total       int
	ExcludedTmp bool
}

func (s Store) FullPreview(ctx context.Context, name, key string, progress FullProgress) (FullArchiveResult, RFFPreview, error) {
	out := RFFPreview{Sample: make([]RFFEntry, 0, fullPreviewLimit)}
	result, err := s.inspectLocalRFF(ctx, name, key, progress, func(h *tar.Header) (io.WriteCloser, error) {
		out.Total++
		kind := "skipped"
		switch {
		case h.PAXRecords["RF.omit"] != "":
			kind = "excluded"
			out.ExcludedTmp = out.ExcludedTmp || h.Name == "opt/tmp"
		case h.Typeflag == tar.TypeDir:
			kind = "directory"
		case h.Typeflag == tar.TypeReg:
			kind = "file"
		}
		if len(out.Sample) < fullPreviewLimit {
			out.Sample = append(out.Sample, RFFEntry{h.Name, h.Size, kind})
		}
		return nil, nil
	})
	if err != nil {
		return FullArchiveResult{}, RFFPreview{}, err
	}
	return result, out, nil
}

// FullStage publishes a private copy of regular files and directories only.
func (s Store) FullStage(ctx context.Context, name, key, digest string, progress FullProgress) (FullArchiveResult, string, error) {
	var zero FullArchiveResult
	d, err := s.fullDir(false)
	if err != nil {
		return zero, "", err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return zero, "", err
	}
	count := 0
	for _, path := range names {
		if strings.HasPrefix(path, "staged-") {
			count++
		}
	}
	if count >= fullStageLimit {
		return zero, "", ErrLimit
	}
	stage, err := os.MkdirTemp(fdPath(d), ".rff-stage-")
	if err != nil {
		return zero, "", err
	}
	defer os.RemoveAll(stage)
	result, err := s.inspectLocalRFF(ctx, name, key, progress, func(h *tar.Header) (io.WriteCloser, error) {
		if h.PAXRecords["RF.omit"] != "" {
			return nil, nil
		}
		// The validator requires canonical opt-relative names and previously
		// declared directory parents. This private tree contains no links.
		target := filepath.Join(stage, h.Name)
		switch h.Typeflag {
		case tar.TypeDir:
			return nil, os.Mkdir(target, 0700)
		case tar.TypeReg:
			free, err := fullFree(d)
			if err != nil {
				return nil, err
			}
			if free < fullReserve || h.Size > free-fullReserve {
				return nil, ErrFullSpace
			}
			return os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		default:
			return nil, nil
		}
	})
	if err != nil {
		return zero, "", err
	}
	if result.SHA256 != digest {
		return zero, "", ErrSource
	}
	if err = ctx.Err(); err != nil {
		return zero, "", err
	}
	published, err := randomName("staged-", "")
	if err != nil {
		return zero, "", err
	}
	if err = os.Rename(stage, filepath.Join(fdPath(d), published)); err != nil {
		return zero, "", err
	}
	if err = d.Sync(); err != nil {
		return zero, "", ErrPublishUncertain
	}
	return result, published, nil
}

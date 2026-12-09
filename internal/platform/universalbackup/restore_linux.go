//go:build linux

package universalbackup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

const MaxRecoveryStages = 4

var ErrRestorePlan = errors.New("BACKUP_RESTORE_PLAN_INVALID_OR_CHANGED")
var ErrPublishUncertain = errors.New("BACKUP_PUBLICATION_UNCERTAIN")

type RecoveryResult struct {
	Directory string `json:"directory"`
	Entries   int    `json:"entries"`
	Bytes     int64  `json:"bytes"`
}

func randomName(prefix, suffix string) (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return prefix + hex.EncodeToString(b[:]) + suffix, nil
}

func validateTree(m Manifest) error {
	kinds := make(map[string]bool, len(m.Entries))
	for _, entry := range m.Entries {
		if !permittedName(entry.Path) || !(within("opt", entry.Path) || isNativePath(entry.Path) && !entry.Directory && entry.Mode == 0600 && entry.Size > 0 && entry.Size <= MaxNativeConfigBytes) || entry.Path == "opt" && !entry.Directory || strings.Count(entry.Path, "/") > 128 {
			return ErrRestorePlan
		}
		kinds[entry.Path] = entry.Directory
	}
	for _, entry := range m.Entries {
		for parent := path.Dir(entry.Path); parent != "."; parent = path.Dir(parent) {
			if dir, ok := kinds[parent]; ok && !dir {
				return ErrRestorePlan
			}
		}
	}
	return nil
}

func validDigest(v string) bool {
	b, e := hex.DecodeString(v)
	return e == nil && len(b) == 32 && v == strings.ToLower(v)
}

// Import copies only the selected regular file; the source is never altered.
// A local source must be on the Entware mount, outside the private store.
func (s Store) ImportLocal(ctx context.Context, source, key string, progress Progress) (Result, error) {
	if _, e := Normalize(s.Root, []string{source}, s.Dir); e != nil {
		return Result{}, e
	}
	f, e := selected(s.Root, source)
	if e != nil {
		return Result{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > MaxArchiveBytes {
		return Result{}, ErrSource
	}
	r, e := os.Open(fdPath(f))
	if e != nil {
		return Result{}, e
	}
	defer r.Close()
	return s.importReader(ctx, filepath.Base(source), key, r, st.Size(), func() error {
		after, e := f.Stat()
		if e != nil || !same(st, after) {
			return ErrSource
		}
		return nil
	}, progress)
}

// ImportLocalDetected imports by content from the authorized Entware mount.
func (s Store) ImportLocalDetected(ctx context.Context, source, key string, progress Progress, fullProgress FullProgress) (Result, FullArchiveResult, error) {
	var zero Result
	var full FullArchiveResult
	if _, err := Normalize(s.Root, []string{source}, s.Dir); err != nil {
		return zero, full, err
	}
	f, err := selected(s.Root, source)
	if err != nil {
		return zero, full, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
		return zero, full, ErrSource
	}
	r, err := os.Open(fdPath(f))
	if err != nil {
		return zero, full, err
	}
	defer r.Close()
	check := func() error {
		after, err := f.Stat()
		if err != nil || !same(st, after) {
			return ErrSource
		}
		return nil
	}
	format, stream, err := DetectBackupUpload(contextReader{ctx, r}, key)
	if err != nil {
		return zero, full, err
	}
	if format == "rff" {
		full, err = s.importFull(ctx, stream, key, st.Size(), check, fullProgress)
		return zero, full, err
	}
	if st.Size() > MaxArchiveBytes {
		return zero, full, ErrLimit
	}
	result, err := s.importReader(ctx, "local."+format, key, stream, st.Size(), check, progress)
	return result, full, err
}

// ImportReader accepts an already authorized, bounded input. The caller must
// propagate any source/transport failure before EOF. No partial is published.
func (s Store) ImportReader(ctx context.Context, name, key string, reader io.Reader, progress Progress) (Result, error) {
	return s.importReader(ctx, name, key, reader, -1, nil, progress)
}

// ImportReaderExact additionally requires the declared archive length. A short
// HTTP upload must never be treated as a successful EOF, even if its prefix
// is independently a valid archive.
func (s Store) ImportReaderExact(ctx context.Context, name, key string, reader io.Reader, expected int64, progress Progress) (Result, error) {
	if expected <= 0 || expected > MaxArchiveBytes {
		return Result{}, ErrLimit
	}
	return s.importReader(ctx, name, key, reader, expected, nil, progress)
}
func (s Store) importReader(ctx context.Context, name, key string, reader io.Reader, expected int64, sourceCheck func() error, progress Progress) (Result, error) {
	ext := ".tar.gz"
	if strings.HasSuffix(name, ".rfub") {
		ext = ".rfub"
		if !ValidKey(key) {
			return Result{}, ErrEncryption
		}
	} else if !strings.HasSuffix(name, ".tar.gz") || key != "" {
		return Result{}, ErrSource
	}
	final, e := randomName("backup-", ext)
	if e != nil {
		return Result{}, e
	}
	d, e := s.dir(true)
	if e != nil {
		return Result{}, e
	}
	defer d.Close()
	rows, e := s.archives(d)
	if e != nil {
		return Result{}, e
	}
	if len(rows) >= MaxArchives {
		return Result{}, ErrLimit
	}
	f, e := os.CreateTemp(fdPath(d), ".import-")
	if e != nil {
		return Result{}, e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	out := &spaceWriter{f: f, dir: fdPath(d)}
	buf := make([]byte, 64<<10)
	var n int64
	for {
		if e = ctx.Err(); e != nil {
			return Result{}, e
		}
		k, re := reader.Read(buf)
		if k > 0 {
			if expected >= 0 && int64(k) > expected-n {
				return Result{}, ErrSource
			}
			if int64(k) > MaxArchiveBytes-n {
				return Result{}, ErrLimit
			}
			w, we := out.Write(buf[:k])
			if we != nil {
				return Result{}, we
			}
			if w != k {
				return Result{}, io.ErrShortWrite
			}
			n += int64(k)
			if progress != nil {
				progress(0, n)
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return Result{}, re
		}
		if k == 0 {
			return Result{}, io.ErrNoProgress
		}
	}
	if n == 0 || expected >= 0 && n != expected {
		return Result{}, ErrSource
	}
	if sourceCheck != nil {
		if e = sourceCheck(); e != nil {
			return Result{}, e
		}
	}
	r, m, e := inspectFile(ctx, f, final, key, nil)
	if e != nil {
		return Result{}, e
	}
	if e = validateTree(m); e != nil {
		return Result{}, e
	}
	if e = f.Sync(); e != nil {
		return Result{}, e
	}
	if e = ctx.Err(); e != nil {
		return Result{}, e
	}
	if e = os.Link(f.Name(), filepath.Join(fdPath(d), final)); e != nil {
		return Result{}, e
	}
	if e = os.Remove(f.Name()); e != nil {
		return Result{}, ErrPublishUncertain
	}
	if e = d.Sync(); e != nil {
		return Result{}, ErrPublishUncertain
	}
	return r, nil
}

func (s Store) Inspect(ctx context.Context, name, key string) (Result, Manifest, error) {
	f, e := s.Open(name)
	if e != nil {
		return Result{}, Manifest{}, e
	}
	defer f.Close()
	r, m, e := inspectFile(ctx, f, name, key, nil)
	if e == nil {
		e = validateTree(m)
	}
	return r, m, e
}

func selection(paths []string, all bool) ([]string, error) {
	if all {
		if len(paths) != 0 {
			return nil, ErrRestorePlan
		}
		return nil, nil
	}
	if len(paths) == 0 || len(paths) > MaxPaths {
		return nil, ErrRestorePlan
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if !permittedName(p) || !(within("opt", p) || isNativePath(p)) || p == "opt" || seen[p] {
			return nil, ErrRestorePlan
		}
		seen[p] = true
	}
	return paths, nil
}

// RestoreStage deliberately has no live write capability. Plaintext is
// materialized only in a new private tree; modes are non-executable. The
// archive manifest is checked to EOF before publishing that tree. Original
// modes/hashes remain in the retained manifest, not applied to live files.
func (s Store) RestoreStage(ctx context.Context, name, key, digest string, paths []string, all bool, progress Progress) (RecoveryResult, error) {
	var result RecoveryResult
	chosen, e := selection(paths, all)
	if e != nil || !validDigest(digest) {
		return result, ErrRestorePlan
	}
	f, e := s.Open(name)
	if e != nil {
		return result, e
	}
	defer f.Close()
	d, e := s.dir(false)
	if e != nil {
		return result, e
	}
	defer d.Close()
	names, e := d.Readdirnames(256)
	if e != nil && e != io.EOF {
		return result, e
	}
	if len(names) >= 256 {
		return result, ErrLimit
	}
	count := 0
	for _, n := range names {
		if strings.HasPrefix(n, "recovery-") || strings.HasPrefix(n, ".restore-") {
			count++
		}
	}
	if count >= MaxRecoveryStages {
		return result, ErrLimit
	}
	var fs syscall.Statfs_t
	reserve := func() error {
		if syscall.Statfs(fdPath(d), &fs) != nil || fs.Bsize <= 0 || uint64(fs.Bavail)*uint64(fs.Bsize) < 32<<20 {
			return ErrStorage
		}
		return nil
	}
	if e = reserve(); e != nil {
		return result, e
	}
	stage, e := os.MkdirTemp(fdPath(d), ".restore-")
	if e != nil {
		return result, e
	}
	defer os.RemoveAll(stage)
	matched := map[string]bool{}
	selected := []Entry{}
	// Implicit parent dirs are restricted to the same private staging tree.
	dirs := map[string]bool{stage: true}
	ensureDir := func(p string) error {
		if !within(stage, p) {
			return ErrRestorePlan
		}
		for q := p; q != stage; q = filepath.Dir(q) {
			dirs[q] = true
			if len(dirs) > MaxEntries+1 {
				return ErrLimit
			}
		}
		return os.MkdirAll(p, 0700)
	}
	visit := func(entry Entry, data io.Reader) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		use := all
		for _, p := range chosen {
			if within(p, entry.Path) {
				matched[p] = true
				use = true
			}
		}
		if !use {
			return nil
		}
		if strings.Count(entry.Path, "/") > 128 || entry.Path == "opt" && !entry.Directory {
			return ErrRestorePlan
		}
		if e := reserve(); e != nil {
			return e
		}
		dst := filepath.Join(stage, entry.Path)
		if !within(stage, dst) {
			return ErrRestorePlan
		}
		if entry.Directory {
			if e := ensureDir(dst); e != nil {
				return e
			}
		} else {
			if e := ensureDir(filepath.Dir(dst)); e != nil {
				return e
			}
			out, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			n, e := io.Copy(&spaceWriter{f: out, dir: fdPath(d)}, contextReader{ctx, data})
			if e == nil && n != entry.Size {
				e = ErrSource
			}
			if e == nil {
				e = out.Sync()
			}
			ce := out.Close()
			if e != nil {
				return e
			}
			if ce != nil {
				return ce
			}
			result.Bytes += n
		}
		selected = append(selected, entry)
		result.Entries++
		if progress != nil {
			progress(result.Entries, result.Bytes)
		}
		return nil
	}
	r, m, e := inspectFile(ctx, f, name, key, visit)
	if e != nil {
		return RecoveryResult{}, e
	}
	if e = validateTree(m); e != nil {
		return RecoveryResult{}, e
	}
	if r.SHA256 != digest || len(matched) != len(chosen) || result.Entries == 0 {
		return RecoveryResult{}, ErrRestorePlan
	}
	// Only the verified manifest is authoritative. Record which entries were
	// selected (the visitor runs before per-file hashes have been computed).
	sel := make(map[string]bool, len(selected))
	for _, v := range selected {
		sel[v.Path] = true
	}
	selected = selected[:0]
	for _, v := range m.Entries {
		if sel[v.Path] {
			selected = append(selected, v)
		}
	}
	receipt := struct {
		Archive  string  `json:"archive"`
		SHA256   string  `json:"sha256"`
		Entries  []Entry `json:"entries"`
		Skipped  int     `json:"skipped"`
		Excluded int     `json:"excluded"`
	}{name, digest, selected, m.Skipped, m.Excluded}
	raw, e := json.Marshal(receipt)
	if e != nil {
		return RecoveryResult{}, e
	}
	rf, e := os.OpenFile(filepath.Join(stage, "RECOVERY-MANIFEST.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return RecoveryResult{}, e
	}
	_, e = rf.Write(raw)
	if e == nil {
		e = rf.Sync()
	}
	ce := rf.Close()
	if e != nil {
		return RecoveryResult{}, e
	}
	if ce != nil {
		return RecoveryResult{}, ce
	}
	for p := range dirs {
		if e = ctx.Err(); e != nil {
			return RecoveryResult{}, e
		}
		df, e := os.Open(p)
		if e != nil {
			return RecoveryResult{}, e
		}
		e = df.Sync()
		df.Close()
		if e != nil {
			return RecoveryResult{}, e
		}
	}
	final, e := randomName("recovery-", "")
	if e != nil {
		return RecoveryResult{}, e
	}
	target := filepath.Join(fdPath(d), final)
	if _, e = os.Lstat(target); !os.IsNotExist(e) {
		return RecoveryResult{}, ErrRestorePlan
	}
	if e = ctx.Err(); e != nil {
		return RecoveryResult{}, e
	}
	if e = os.Rename(stage, target); e != nil {
		return RecoveryResult{}, e
	}
	if e = d.Sync(); e != nil {
		return RecoveryResult{}, ErrPublishUncertain
	}
	result.Directory = filepath.Join(s.Dir, final)
	return result, nil
}

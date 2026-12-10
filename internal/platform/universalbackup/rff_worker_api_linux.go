//go:build linux

package universalbackup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func OpenRFFSpool(p string) (*os.File, error) {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || within("/opt", p) || within("/proc", p) || within("/sys", p) || within("/dev", p) {
		return nil, ErrOffline
	}
	pin, err := openRoot(p)
	if err != nil {
		return nil, err
	}
	defer pin.Close()
	st, err := pin.Stat()
	if err != nil {
		return nil, err
	}
	raw, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() || raw.Uid != 0 || st.Mode() != os.ModeDir|0700 {
		return nil, ErrOffline
	}
	disk, err := workerDisk(uint64(raw.Dev))
	if err != nil {
		return nil, err
	}
	opt, err := os.Stat("/opt")
	if err != nil {
		return nil, err
	}
	optRaw, ok := opt.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, ErrOffline
	}
	protected, err := workerDisk(uint64(optRaw.Dev))
	if err != nil || disk == protected {
		return nil, ErrOffline
	}
	return os.Open(fdPath(pin))
}

func OpenRFFSpoolArchive(d *os.File, id string) (*os.File, error) {
	if !workerID.MatchString(id) {
		return nil, ErrOffline
	}
	return privateFile(d, id+".rff")
}

func StoreRFFUpload(ctx context.Context, d *os.File, id string, src io.Reader, n int64) (RFFFormat, error) {
	if !workerID.MatchString(id) || n <= 0 {
		return RFFFormat{}, ErrOffline
	}
	br := bufio.NewReader(contextReader{ctx, src})
	prefix, err := br.Peek(envelopeHeader)
	if err != nil {
		return RFFFormat{}, err
	}
	format, _, err := readRFFHeader(bufio.NewReader(bytes.NewReader(prefix)))
	if err != nil {
		return RFFFormat{}, err
	}
	free, err := fullFree(d)
	if err != nil {
		return RFFFormat{}, err
	}
	if n > free-fullReserve {
		return RFFFormat{}, ErrFullSpace
	}
	f, err := os.CreateTemp(fdPath(d), ".rff-incoming-")
	if err != nil {
		return RFFFormat{}, err
	}
	defer f.Close()
	defer os.Remove(f.Name())
	count, err := io.Copy(&fullSpaceWriter{f: f, d: d}, io.LimitReader(br, n+1))
	if err != nil {
		return RFFFormat{}, err
	}
	if count != n {
		return RFFFormat{}, ErrSource
	}
	if err = ctx.Err(); err != nil {
		return RFFFormat{}, err
	}
	if err = f.Sync(); err != nil {
		return RFFFormat{}, err
	}
	if err = os.Link(f.Name(), filepath.Join(fdPath(d), id+".rff")); err != nil {
		return RFFFormat{}, err
	}
	if err = os.Remove(f.Name()); err != nil {
		return RFFFormat{}, ErrPublishUncertain
	}
	return format, d.Sync()
}

func PreviewRFFWorkerArchive(ctx context.Context, f *os.File, key string) (FullResult, RFFPreview, error) {
	out := RFFPreview{Sample: []RFFEntry{}}
	budget, err := fullBudget()
	if err != nil {
		return FullResult{}, out, err
	}
	format, _, err := readRFFHeader(bufio.NewReader(f))
	if err != nil {
		return FullResult{}, out, err
	}
	if !format.Encrypted {
		key = ""
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return FullResult{}, out, err
	}
	result, err := inspectRFF(ctx, f, key, budget, nil, func(h *tar.Header) (io.WriteCloser, error) {
		keep, err := workerEntry(h)
		if err != nil {
			return nil, &offlinePathError{h.Name, err}
		}
		out.Total++
		kind := "file"
		if !keep {
			kind = "excluded"
			out.ExcludedTmp = out.ExcludedTmp || h.Name == "opt/tmp"
		} else if h.Typeflag == tar.TypeDir {
			kind = "directory"
		} else if h.Typeflag != tar.TypeReg {
			kind = "special"
		}
		if len(out.Sample) < fullPreviewLimit {
			out.Sample = append(out.Sample, RFFEntry{h.Name, h.Size, kind})
		}
		return nil, nil
	})
	return result, out, err
}

func CheckRFFWorkerVolume(f *os.File, volume, mount string) error {
	d, _, err := rffWorkerTarget(volume, f)
	if err != nil {
		return err
	}
	defer d.Close()
	actual, err := mountID(d)
	if err != nil || mount != actual {
		return ErrOffline
	}
	_, err = targetOfflineLostFound(d, actual)
	return err
}

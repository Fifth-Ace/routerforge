//go:build linux

package universalbackup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
	"github.com/klauspost/compress/zstd"
)

// FullResult describes an authenticated, file-wise capture, not a bootable or
// application-consistent recovery point. Omitted nodes are explicitly recorded.
type FullResult struct {
	fb.Result
	Format RFFFormat `json:"format"`
	SHA256 string    `json:"sha256"`
}

// FullCapture is an internal engine entry point, not an HTTP endpoint. The
// caller owns destination identity, exclusion policy, quiescence, free space,
// publication and read-back verification. Never write into a captured path.
func FullCapture(ctx context.Context, dst io.Writer, key string, opt fb.Options) (FullResult, error) {
	root, e := openRoot("/opt")
	if e != nil {
		return FullResult{}, e
	}
	defer root.Close()
	return captureFullRoot(ctx, root, dst, key, opt, func() error {
		now, e := openRoot("/opt")
		if e != nil {
			return e
		}
		defer now.Close()
		a, e := root.Stat()
		if e != nil {
			return e
		}
		b, e := now.Stat()
		if e != nil || !os.SameFile(a, b) {
			return ErrSource
		}
		old, e := mountID(root)
		if e != nil {
			return e
		}
		current, e := mountID(now)
		if e != nil || old != current {
			return ErrSource
		}
		return nil
	})
}
func captureFullRoot(ctx context.Context, root *os.File, dst io.Writer, key string, opt fb.Options, final func() error) (FullResult, error) {
	return captureRFF(ctx, root, dst, key, opt, final, RFFOptions{Encrypted: true})
}

func captureRFF(ctx context.Context, root *os.File, dst io.Writer, key string, opt fb.Options, final func() error, options RFFOptions) (FullResult, error) {
	var zero FullResult
	limit, e := opt.Budget.EnvelopeLimit()
	if e != nil {
		return zero, e
	}
	if len(opt.Native) > 0 && !validNativeConfig(opt.Native) {
		return zero, ErrNativeConfig
	}
	format, header, e := options.header()
	if e != nil {
		return zero, e
	}
	if options.Encrypted != ValidKey(key) || (!options.Encrypted && key != "") {
		return zero, ErrEncryption
	}
	hash := sha256.New()
	out := io.MultiWriter(dst, hash)
	if e = writeFull(out, header); e != nil {
		return zero, e
	}
	enc, e := newBoundEnvelopeWriter(out, key, header, options.Encrypted)
	if e != nil {
		return zero, e
	}
	enc.limit = limit
	defer func() { clear(enc.buf) }()
	compressed, e := zstd.NewWriter(enc, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(rffWindow), zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(format.Level)))
	if e != nil {
		return zero, e
	}
	r, e := fb.CaptureTar(ctx, root, compressed, opt)
	if e != nil {
		// Reset discards buffered data without finalizing an invalid archive.
		compressed.Reset(io.Discard)
		return zero, e
	}
	if e = compressed.Close(); e != nil {
		return zero, e
	}
	if final != nil {
		if e = final(); e != nil {
			return zero, e
		}
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	if e = enc.Close(); e != nil {
		return zero, e
	}
	return FullResult{Result: r, Format: format, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

// FullVerify checks legacy RFF and version 2 without writing any files.
func FullVerify(ctx context.Context, src io.Reader, key string, b fb.Budget, progress fb.Progress) (FullResult, error) {
	return inspectRFF(ctx, src, key, b, progress, nil)
}

func inspectRFF(ctx context.Context, src io.Reader, key string, b fb.Budget, progress fb.Progress, visit fb.EntryVisitor) (FullResult, error) {
	var zero FullResult
	limit, e := b.EnvelopeLimit()
	if e != nil {
		return zero, e
	}
	hash := sha256.New()
	br := bufio.NewReader(io.TeeReader(contextReader{ctx, src}, hash))
	format, binding, e := readRFFHeader(br)
	if e != nil {
		return zero, e
	}
	enc, e := newBoundEnvelopeReader(br, key, binding, format.Encrypted)
	if e != nil {
		return zero, e
	}
	enc.limit = limit
	var r fb.Result
	if format.Version == 1 {
		r, e = fb.VerifyGzipEntries(ctx, enc, b, progress, visit)
	} else {
		// Authenticate the first record before a decoder can see any compressed data.
		if e = enc.next(); e != nil {
			return zero, e
		}
		zr, err := zstd.NewReader(enc, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(rffWindow), zstd.WithDecoderMaxMemory(16<<20))
		if err != nil {
			return zero, err
		}
		defer zr.Close()
		r, e = fb.VerifyTarEntries(ctx, zr, b, progress, visit)
	}
	if e != nil {
		return zero, e
	}
	if !enc.done {
		return zero, ErrRFFIntegrity
	}
	return FullResult{Result: r, Format: format, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

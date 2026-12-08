//go:build linux

package universalbackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"

	fb "github.com/Fifth-Ace/routerforge/internal/platform/fullbackup"
)

// FullResult describes an authenticated, file-wise capture, not a bootable or
// application-consistent recovery point. Omitted nodes are explicitly recorded.
type FullResult struct {
	fb.Result
	SHA256 string `json:"sha256"`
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
	var zero FullResult
	limit, e := opt.Budget.EnvelopeLimit()
	if e != nil {
		return zero, e
	}
	if len(opt.Native) > 0 && !validNativeConfig(opt.Native) {
		return zero, ErrNativeConfig
	}
	hash := sha256.New()
	enc, e := newEnvelopeWriter(io.MultiWriter(dst, hash), key)
	if e != nil {
		return zero, e
	}
	enc.limit = limit
	r, e := fb.Capture(ctx, root, enc, opt)
	if e != nil {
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
	return FullResult{r, hex.EncodeToString(hash.Sum(nil))}, nil
}

// FullVerify rejects legacy RFUB and RFOM and checks the authenticated EOF,
// framing, object metadata and resource budget without writing any files.
func FullVerify(ctx context.Context, src io.Reader, key string, b fb.Budget, progress fb.Progress) (FullResult, error) {
	var zero FullResult
	limit, e := b.EnvelopeLimit()
	if e != nil {
		return zero, e
	}
	hash := sha256.New()
	enc, e := newEnvelopeReader(io.TeeReader(contextReader{ctx, src}, hash), key)
	if e != nil {
		return zero, e
	}
	enc.limit = limit
	r, e := fb.Verify(ctx, enc, b, progress)
	if e != nil {
		return zero, e
	}
	return FullResult{r, hex.EncodeToString(hash.Sum(nil))}, nil
}

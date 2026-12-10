// Package backupupload defines the narrowly scoped streaming backup upload
// protocol shared by Core and Admin. No client-supplied path is accepted.
package backupupload

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	CorePath              = "/api/modules/admin/files/universal-backup/upload"
	ConfirmHeader         = "X-RouterForge-Backup-Upload"
	ConfirmValue          = "IMPORT_BACKUP_UPLOAD"
	FormatHeader          = "X-RouterForge-Backup-Format"
	MaxArchiveBytes int64 = (2 << 30) + (64 << 20)
	KeyBytes        int64 = 64 // hex key prefix in the body, never in the URL or headers
	Timeout               = 30 * time.Minute
	IdleTimeout           = 60 * time.Second
)

type Input struct {
	Format       string
	ArchiveBytes int64
}

// Validate checks framing before consuming any bytes. Content-Length is
// mandatory; the binary body is [64 ASCII hex key bytes for RFUB or auto-key] + archive.
func Validate(r *http.Request) (Input, int) {
	var in Input
	if r.Method != http.MethodPost {
		return in, http.StatusMethodNotAllowed
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Encoding") != "" || len(r.TransferEncoding) != 0 || len(r.Trailer) != 0 || r.Body == nil || r.Body == http.NoBody {
		return in, http.StatusBadRequest
	}
	if len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/octet-stream" {
		return in, http.StatusUnsupportedMediaType
	}
	if len(r.Header.Values(ConfirmHeader)) != 1 || r.Header.Get(ConfirmHeader) != ConfirmValue || len(r.Header.Values(FormatHeader)) != 1 {
		return in, http.StatusBadRequest
	}
	in.Format = r.Header.Get(FormatHeader)
	var prefix int64
	switch in.Format {
	case "rfub", "auto-key":
		prefix = KeyBytes
	case "tar.gz", "auto", "recovery-rff":
	default:
		return Input{}, http.StatusBadRequest
	}
	if r.ContentLength < 0 {
		return Input{}, http.StatusLengthRequired
	}
	if r.ContentLength > MaxArchiveBytes+prefix {
		return Input{}, http.StatusRequestEntityTooLarge
	}
	if r.ContentLength <= prefix {
		return Input{}, http.StatusBadRequest
	}
	in.ArchiveBytes = r.ContentLength - prefix
	return in, 0
}

type budgetBody struct {
	io.ReadCloser
	ctx         context.Context
	deadline    time.Time
	setDeadline func(time.Time) error
	mu          sync.Mutex
}

func (b *budgetBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if e := b.ctx.Err(); e != nil {
		b.mu.Unlock()
		return 0, e
	}
	next := time.Now().Add(IdleTimeout)
	if next.After(b.deadline) {
		next = b.deadline
	}
	e := b.setDeadline(next)
	b.mu.Unlock()
	if e != nil {
		return 0, e
	}
	return b.ReadCloser.Read(p)
}

// Stream sets a deadline only on this request, not the HTTP server. Closing
// the connection for this HTTP/1 request also prevents a partially read body
// from being reused. No body is read or buffered by this helper.
// The caller must defer finish, and must not extend other routes' deadlines.
func Stream(w http.ResponseWriter, r *http.Request) (*http.Request, func(), error) {
	if r.ContentLength <= 0 || r.ContentLength > MaxArchiveBytes+KeyBytes {
		return nil, nil, errors.New("invalid upload length")
	}
	ctx, cancel := context.WithTimeout(r.Context(), Timeout)
	deadline, _ := ctx.Deadline()
	rc := http.NewResponseController(w)
	first := time.Now().Add(IdleTimeout)
	if first.After(deadline) {
		first = deadline
	}
	if e := rc.SetReadDeadline(first); e != nil {
		cancel()
		return nil, nil, e
	}
	w.Header().Set("Connection", "close")
	clone := r.Clone(ctx)
	clone.Close = true
	clone.GetBody = nil // never replay an upload
	body := &budgetBody{ReadCloser: http.MaxBytesReader(w, r.Body, r.ContentLength), ctx: ctx, deadline: deadline, setDeadline: rc.SetReadDeadline}
	clone.Body = body
	// Wake an idle request when the user cancels or the authorized context ends.
	// Wait for this callback before returning so it cannot change the deadline of
	// a subsequent request on a reused connection/stream.
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		body.mu.Lock()
		defer body.mu.Unlock()
		_ = rc.SetReadDeadline(time.Now())
	})
	finish := func() {
		if !stop() {
			<-done
		}
		cancel()
	}
	return clone, finish, nil
}

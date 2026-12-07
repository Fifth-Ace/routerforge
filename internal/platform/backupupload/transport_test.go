package backupupload

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

func inputRequest() *http.Request {
	r := httptest.NewRequest(http.MethodPost, CorePath, strings.NewReader(strings.Repeat("a", 65)))
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set(ConfirmHeader, ConfirmValue)
	r.Header.Set(FormatHeader, "rfub")
	return r
}

func TestValidateUploadFraming(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*http.Request)
		status int
	}{
		{"rfub", func(r *http.Request) {}, 0},
		{"plain", func(r *http.Request) { r.Header.Set(FormatHeader, "tar.gz") }, 0},
		{"wrong method", func(r *http.Request) { r.Method = "GET" }, 405},
		{"query", func(r *http.Request) { r.URL.RawQuery = "key=secret" }, 400},
		{"force query", func(r *http.Request) { r.URL.ForceQuery = true }, 400},
		{"mime", func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }, 415},
		{"confirm", func(r *http.Request) { r.Header.Del(ConfirmHeader) }, 400},
		{"duplicate", func(r *http.Request) { r.Header.Add(FormatHeader, "rfub") }, 400},
		{"format", func(r *http.Request) { r.Header.Set(FormatHeader, "zip") }, 400},
		{"chunked", func(r *http.Request) { r.TransferEncoding = []string{"chunked"} }, 400},
		{"encoded", func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }, 400},
		{"no length", func(r *http.Request) { r.ContentLength = -1 }, 411},
		{"no archive", func(r *http.Request) { r.ContentLength = KeyBytes }, 400},
		{"limit", func(r *http.Request) { r.ContentLength = MaxArchiveBytes + KeyBytes }, 0},
		{"oversize", func(r *http.Request) { r.ContentLength = MaxArchiveBytes + KeyBytes + 1 }, 413},
		{"plain oversize", func(r *http.Request) { r.Header.Set(FormatHeader, "tar.gz"); r.ContentLength = MaxArchiveBytes + 1 }, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := inputRequest()
			tc.edit(r)
			in, status := Validate(r)
			if status != tc.status {
				t.Fatalf("status=%d want %d", status, tc.status)
			}
			if status == 0 {
				n := r.ContentLength
				if in.Format == "rfub" {
					n -= KeyBytes
				}
				if in.ArchiveBytes != n {
					t.Fatal(in)
				}
			}
		})
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetReadDeadline(d time.Time) error {
	w.deadlines = append(w.deadlines, d)
	return nil
}

func TestStreamBoundedWithoutPrebuffering(t *testing.T) {
	r := inputRequest()
	pipe, writer := io.Pipe()
	defer pipe.Close()
	defer writer.Close()
	r.Body = pipe
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	stream, finish, e := Stream(w, r)
	if e != nil {
		t.Fatal(e)
	}
	defer finish()
	if len(w.deadlines) != 1 || stream.GetBody != nil || !stream.Close || w.Header().Get("Connection") != "close" {
		t.Fatal("wrong stream framing")
	}
	go func() { _, _ = writer.Write([]byte(strings.Repeat("x", 66))); _ = writer.Close() }()
	got, e := io.ReadAll(stream.Body)
	if e == nil || len(got) != 65 {
		t.Fatalf("read %d, err=%v", len(got), e)
	}
	if len(w.deadlines) < 2 {
		t.Fatal("deadline not renewed on read")
	}
}

func TestStreamFailsClosedWithoutDeadlineSupport(t *testing.T) {
	if _, _, e := Stream(httptest.NewRecorder(), inputRequest()); e == nil {
		t.Fatal("accepted unsupported deadline")
	}
}

func TestStreamCancellationInterruptsRealHTTPRead(t *testing.T) {
	started := make(chan context.CancelFunc, 1)
	done := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stream, finish, e := Stream(w, r.WithContext(ctx))
		if e != nil {
			done <- e
			return
		}
		defer finish()
		started <- cancel
		_, e = io.Copy(io.Discard, stream.Body)
		done <- e
	}))
	defer srv.Close()
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	req, e := http.NewRequest("POST", srv.URL, pr)
	if e != nil {
		t.Fatal(e)
	}
	req.ContentLength = 65
	client := &http.Client{Timeout: 5 * time.Second}
	responseDone := make(chan struct{})
	go func() {
		defer close(responseDone)
		resp, e := client.Do(req)
		if e == nil {
			resp.Body.Close()
		}
	}()
	select {
	case cancel := <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("handler not started")
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("canceled read succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel failed to wake read")
	}
	pw.Close()
	select {
	case <-responseDone:
	case <-time.After(3 * time.Second):
		t.Fatal("client did not stop")
	}
}

// Portable two-hop test of the actual net/http streaming primitive. Core's
// own secured routing and Unix transport are exercised by its CI tests.
func TestStreamThroughReverseProxy(t *testing.T) {
	const total = 128 << 10
	first := make(chan bool, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in, status := Validate(r)
		if status != 0 || in.ArchiveBytes != total {
			first <- false
			w.WriteHeader(400)
			return
		}
		stream, finish, e := Stream(w, r)
		if e != nil {
			first <- false
			w.WriteHeader(503)
			return
		}
		defer finish()
		prefix := make([]byte, total/2)
		_, e = io.ReadFull(stream.Body, prefix)
		first <- e == nil && string(prefix) == strings.Repeat("a", total/2)
		tail, e := io.ReadAll(stream.Body)
		if e != nil || string(tail) != strings.Repeat("b", total/2) {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(200)
	}))
	defer backend.Close()
	upstream, _ := url.Parse(backend.URL)
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	gateway := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, status := Validate(r)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		stream, finish, e := Stream(w, r)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		defer finish()
		proxy.ServeHTTP(w, stream)
	}))
	gateway.Config.ReadTimeout = 500 * time.Millisecond
	gateway.Start()
	defer gateway.Close()
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	req, e := http.NewRequest("POST", gateway.URL, pr)
	if e != nil {
		t.Fatal(e)
	}
	req.ContentLength = total
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(ConfirmHeader, ConfirmValue)
	req.Header.Set(FormatHeader, "tar.gz")
	result := make(chan int, 1)
	go func() {
		resp, e := (&http.Client{Timeout: 6 * time.Second}).Do(req)
		if e != nil {
			result <- 0
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		result <- resp.StatusCode
	}()
	go func() { _, _ = io.WriteString(pw, strings.Repeat("a", total/2)) }()
	select {
	case ok := <-first:
		if !ok {
			t.Fatal("wrong forwarded prefix")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("proxy buffered the stream")
	}
	time.Sleep(650 * time.Millisecond)
	if _, e = io.WriteString(pw, strings.Repeat("b", total/2)); e != nil {
		t.Fatal(e)
	}
	pw.Close()
	select {
	case status := <-result:
		if status != 200 {
			t.Fatal(status)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("proxy did not complete")
	}
}

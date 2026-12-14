package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNativeFileWebSocketStream(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	_ = a.SetDeadline(time.Now().Add(5 * time.Second))
	_ = b.SetDeadline(time.Now().Add(5 * time.Second))
	stream := &nativeFileConn{Conn: a, reader: bufio.NewReader(a)}
	done := make(chan error, 1)
	go func() {
		op, p, e := readTerminalFrame(b)
		if e != nil || op != 2 || !bytes.Equal(p, []byte("request")) {
			done <- errTerminalFrame
			return
		}
		if _, e = b.Write([]byte{0x89, 1, 'p'}); e != nil {
			done <- e
			return
		}
		op, p, e = readTerminalFrame(b)
		if e != nil || op != 10 || !bytes.Equal(p, []byte("p")) {
			done <- errTerminalFrame
			return
		}
		_, e = b.Write([]byte{0x82, 5, 'r', 'e', 'p', 'l', 'y'})
		done <- e
	}()
	if n, e := stream.Write([]byte("request")); e != nil || n != 7 {
		t.Fatal(n, e)
	}
	p := make([]byte, 5)
	if _, e := io.ReadFull(stream, p); e != nil || string(p) != "reply" {
		t.Fatal(string(p), e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestNativeManagementUpgradeGuard(t *testing.T) {
	h := handler(fixed{state: monitorState(t, true)}, newMonitor())
	for _, mode := range []string{"terminal", "files", "proxy"} {
		path := "/v1/management-" + mode + "/ws"
		if nativeMode(path) != mode || nativeMode(path+"/") != "" {
			t.Fatal(path)
		}
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(path, w.Code)
		}
		r.Header.Set("X-RouterForge-Module-Authorized", "core-authorized-v1")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatal(path, w.Code)
		}
	}
}

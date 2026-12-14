package main

import (
	"bytes"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestPortableRequest(t *testing.T) {
	id := strings.Repeat("a", 32)
	snap := strings.Repeat("b", 64)
	key := strings.Repeat("c", 64)
	cases := []struct {
		raw   string
		valid bool
		size  int64
	}{
		{`{"action":"portable-download","id":"` + id + `"}`, true, 0},
		{`{"action":"portable-download","id":"` + id + `","storage":"nas:backup_1"}`, true, 0},
		{`{"action":"portable-download","id":"` + id + `","storage":"nas:../etc"}`, false, 0},
		{`{"action":"portable-import","size":123,"key":null,"storage":"nas:backup_1"}`, true, 123},
		{`{"action":"portable-export","profile":"nas_1","snapshot":"` + snap + `","compression":"balanced","key":"` + key + `"}`, true, 0},
		{`{"action":"portable-export","profile":"local","snapshot":"` + snap + `","compression":"fast","key":null}`, true, 0},
		{`{"action":"portable-import","size":41943040,"key":null}`, true, 41943040},
		{`{"action":"portable-import","size":9007199254740992,"key":null}`, false, 0},
		{`{"action":"portable-import","size":1.5,"key":null}`, false, 0},
		{`{"action":"portable-import","size":0,"key":null}`, false, 0},
		{`{"action":"portable-import","size":1,"key":"bad"}`, false, 0},
		{`{"action":"portable-import","size":1,"key":null,"key":null}`, false, 0},
		{`{"action":"portable-download","id":"../../etc/passwd"}`, false, 0},
		{`{"action":"portable-export","profile":"x;id","snapshot":"` + snap + `","compression":"fast","key":null}`, false, 0},
		{`{"action":"portable-export","profile":"local","snapshot":"` + snap + `","compression":"fast","key":null,"command":"id"}`, false, 0},
	}
	for i, c := range cases {
		_, size, ok := portableRequest([]byte(c.raw))
		if ok != c.valid || ok && size != c.size {
			t.Fatalf("case %d: valid=%t size=%d", i, ok, size)
		}
		if validBackupRPC([]byte(c.raw), false) || validBackupRPC([]byte(c.raw), true) {
			t.Fatalf("case %d admitted by legacy RPC", i)
		}
	}
	if !validBackupRPC([]byte(`{"action":"portable-list"}`), false) || validBackupRPC([]byte(`{"action":"portable-list"}`), true) {
		t.Fatal("catalogue route")
	}
}

func TestPortableNativeDownload(t *testing.T) {
	data := bytes.Repeat([]byte("RF"), portableChunk*33+11)
	id := strings.Repeat("a", 32)
	for _, success := range []bool{true, false} {
		var worker, commands bytes.Buffer
		writer := &terminalWriter{out: &worker}
		if e := portableFrame(writer, "meta", int64(len(data))); e != nil {
			t.Fatal(e)
		}
		for start := 0; start < len(data); start += portableChunk {
			end := min(start+portableChunk, len(data))
			if e := writer.frame(2, data[start:end]); e != nil {
				t.Fatal(e)
			}
		}
		if success {
			_ = writer.state("closed", "")
			_ = writer.frame(8, []byte{3, 232})
		} else {
			_ = writer.state("error", "RFF_DOWNLOAD_CHANGED")
		}
		w := httptest.NewRecorder()
		raw := []byte(`{"action":"portable-download","id":"` + id + `","storage":"nas:fixture"}`)
		started, e := portableHTTPDownload(w, &worker, &commands, raw, id)
		if !started || (e == nil) != success {
			t.Fatalf("success=%t started=%t err=%v", success, started, e)
		}
		if success {
			if !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("Content-Length") != strconv.Itoa(len(data)) || !strings.Contains(w.Header().Get("Content-Disposition"), id+".rff") {
				t.Fatal("download bytes or headers")
			}
		} else if w.Body.Len() >= len(data) {
			t.Fatal("corrupt transfer delivered as complete")
		}
		op, p, e := readTerminalFrame(&commands)
		if e != nil || op != 1 || !bytes.Equal(p, raw) {
			t.Fatal("request frame")
		}
		count := 0
		for {
			op, p, e = readTerminalFrame(&commands)
			if e == io.EOF {
				break
			}
			if e != nil || op != 1 || string(p) != "ack" {
				t.Fatal("ack frame")
			}
			count++
		}
		if count != (len(data)+portableWindow-1)/portableWindow {
			t.Fatalf("ack count %d", count)
		}
	}
}

func TestPortableStorageRPC(t *testing.T) {
	req := []byte(`{"action":"portable-export-start","profile":"local","snapshot":"` + strings.Repeat("a", 64) + `","compression":"balanced","key":null,"storage":"nas:fixture"}`)
	if !validBackupRPC(req, true) || validBackupRPC(req, false) {
		t.Fatal("credential route required")
	}
	if !validBackupRPC([]byte(`{"action":"portable-list","storage":"nas:fixture"}`), false) {
		t.Fatal("NAS list")
	}
}

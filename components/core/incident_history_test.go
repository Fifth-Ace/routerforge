package main

import (
	"bytes"
	platformevents "github.com/Fifth-Ace/routerforge/internal/platform/events"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestWave3HistoryMetadata(t *testing.T) {
	r := platformevents.NewRing(4)
	id, _ := platformevents.NewEventID()
	now := time.Now().UTC()
	r.Add(platformevents.Event{Time: now, Component: "dns", Type: "module.health.down", Severity: platformevents.Warning, Message: "secret token", ObjectID: "secret host", TransactionID: "secret transaction", IncidentID: id, Context: map[string]any{"secret": "token"}})
	b, err := historyEncode(r)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("secret")) || bytes.Contains(b, []byte("token")) {
		t.Fatal("raw material")
	}
	rows, err := historyDecode(b, 4)
	if err != nil || len(rows) != 1 || rows[0].IncidentID != id {
		t.Fatal(rows, err)
	}
	restored := platformevents.NewRing(4)
	restored.RestoreHistory(rows[0])
	again, err := historyEncode(restored)
	if err != nil || !bytes.Equal(b, again) {
		t.Fatal("history identity drift", err)
	}
	if _, err = historyDecode(append(b, []byte(" {}")...), 4); err == nil {
		t.Fatal("trailing accepted")
	}
}
func TestWave3HistoryRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX history modes require Linux")
	}
	path := filepath.Join(t.TempDir(), "history.json")
	r := platformevents.NewRing(4)
	h := &incidentHistory{}
	if !h.init(path, r) {
		t.Fatal("init")
	}
	r.Add(platformevents.Event{Component: "core", Type: "core.ready", Severity: platformevents.Info, Time: time.Now()})
	if err := h.flush(path, r, time.Now()); err != nil {
		t.Fatal(err)
	}
	r2 := platformevents.NewRing(4)
	h2 := &incidentHistory{}
	if !h2.init(path, r2) || r2.Len() != 1 {
		t.Fatal("restore")
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	h3 := &incidentHistory{}
	if h3.init(path, platformevents.NewRing(4)) {
		t.Fatal("corruption accepted")
	}
	if err := h3.flush(path, r, time.Now()); err == nil {
		t.Fatal("overwrote corruption")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "broken" {
		t.Fatal("corrupt file changed")
	}
}

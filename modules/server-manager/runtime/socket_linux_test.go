package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSocketExclusiveAndPrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rf.sock")
	if err := os.WriteFile(p, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := listen(p); err == nil {
		l.Close()
		t.Fatal("existing file accepted")
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "preserve" {
		t.Fatal("file changed")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	l, err := listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	if l2, err := listen(p); err == nil {
		l2.Close()
		t.Fatal("duplicate listener")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatal("socket not removed on close")
	}
}

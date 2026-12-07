package lite

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestGateReceiptCacheAvoidsRepeatedWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owned.json")
	var c gateReceiptCache
	n := 0
	write := func(path string, b []byte) error {
		n++
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, b, 0600); err != nil {
			return err
		}
		// Windows does not permit replacing an existing file via os.Rename.
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return os.Rename(tmp, path)
	}
	a := []byte("plan A")
	b := []byte("plan B")
	must := func(data []byte, want int) {
		t.Helper()
		if err := c.persist(path, data, write); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("writes=%d want %d", n, want)
		}
	}
	must(a, 1)
	// Windows does not expose POSIX permission bits; the production cache is
	// Linux and conservatively writes again on files without mode 0600.
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Skip("POSIX mode 0600 unavailable")
	}
	for i := 0; i < 30; i++ {
		must(a, 1)
	}
	must(b, 2)
	if err := os.WriteFile(path, a, 0600); err != nil {
		t.Fatal(err)
	}
	must(b, 3)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	must(b, 4)
	// A restart cannot treat an unverified receipt as durably written.
	c = gateReceiptCache{}
	must(b, 5)
	// A failed sync/write cannot establish the cache, even if it leaves bytes.
	c = gateReceiptCache{}
	bad := func(path string, b []byte) error {
		if err := write(path, b); err != nil {
			return err
		}
		return errors.New("sync failed")
	}
	if err := c.persist(path, b, bad); err == nil {
		t.Fatal("failed persistence accepted")
	}
	must(b, 7)
	must(b, 7)
}

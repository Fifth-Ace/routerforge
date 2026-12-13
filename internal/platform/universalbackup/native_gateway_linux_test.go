//go:build linux

package universalbackup

import (
	"bytes"
	"compress/gzip"
	"context"
	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestGatewayRegistryBackupExclusion(t *testing.T) {
	s, _ := fixture(t)
	p := filepath.Join(s.Root, keeneticrci.GatewayStateRelative)
	if e := os.MkdirAll(p, 0700); e != nil {
		t.Fatal(e)
	}
	f := filepath.Join(p, "registry.json")
	if e := os.WriteFile(f, []byte("GATEWAY_PRIVATE_DIGEST_FIXTURE"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := Normalize(s.Root, []string{f}, s.Dir); e == nil {
		t.Fatal("direct selection accepted")
	}
	var out bytes.Buffer
	if _, e := Capture(context.Background(), &out, s.Root, s.Dir, []string{filepath.Join(s.Root, "var/lib/routerforge")}, nil); e != nil {
		t.Fatal(e)
	}
	gz, e := gzip.NewReader(bytes.NewReader(out.Bytes()))
	if e != nil {
		t.Fatal(e)
	}
	defer gz.Close()
	b, e := io.ReadAll(gz)
	if e != nil || bytes.Contains(b, []byte("GATEWAY_PRIVATE_DIGEST_FIXTURE")) {
		t.Fatal("registry leaked", e)
	}
	full, _, _, _ := fullFixture(t)
	for _, encrypted := range []bool{false, true} {
		paths, e := full.fullExclusions(encrypted)
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, p := range paths {
			if p == "opt/"+keeneticrci.GatewayStateRelative {
				found = true
			}
		}
		if !found {
			t.Fatal("registry not excluded")
		}
	}
}

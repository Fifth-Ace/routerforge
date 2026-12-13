//go:build linux

package universalbackup

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Fifth-Ace/routerforge/internal/platform/keeneticrci"
)

func TestKeeneticCredentialExcludedFromSelectiveArchive(t *testing.T) {
	s, _ := fixture(t)
	p := filepath.Join(s.Root, keeneticrci.StateRelative)
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(p, "credential.json")
	if err := os.WriteFile(secret, []byte("RF_PRIVATE_TOKEN_FIXTURE"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Normalize(s.Root, []string{secret}, s.Dir); err == nil {
		t.Fatal("direct credential selection accepted")
	}
	var out bytes.Buffer
	if _, err := Capture(context.Background(), &out, s.Root, s.Dir, []string{filepath.Join(s.Root, "var/lib/routerforge")}, nil); err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil || bytes.Contains(raw, []byte("RF_PRIVATE_TOKEN_FIXTURE")) {
		t.Fatal("credential leaked", err)
	}
}
func TestKeeneticCredentialFullArchivePolicy(t *testing.T) {
	s, _, _, _ := fullFixture(t)
	for _, encrypted := range []bool{false, true} {
		excludes, err := s.fullExclusions(encrypted)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, p := range excludes {
			if p == "opt/"+keeneticrci.StateRelative {
				found = true
			}
		}
		if found == encrypted {
			t.Fatalf("incorrect credential exclusion encrypted=%t", encrypted)
		}
	}
}

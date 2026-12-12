//go:build linux

package universalbackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The isolated test uses a real recursive file-content digest. Production
// integration must use workerFingerprint, including full RFF metadata.
func currentContentFixtureDigest(ctx context.Context, p *os.File, n string) (uint64, string, error) {
	f, e := currentSwapOpen(p, n, 0)
	if e != nil {
		return 0, "", e
	}
	defer f.Close()
	st, e := currentSwapStat(f)
	if e != nil {
		return 0, "", e
	}
	root := filepath.Join("/proc/self/fd", strconv.FormatUint(uint64(p.Fd()), 10), n)
	h := sha256.New()
	e = filepath.Walk(root, func(path string, info os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		io.WriteString(h, rel+"\x00"+info.Mode().String()+"\x00")
		if info.Mode().IsRegular() {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			h.Write(b)
		}
		return nil
	})
	return st.Ino, hex.EncodeToString(h.Sum(nil)), e
}
func TestCurrentContentSealSplitAndTamper(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	ctx := context.Background()
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	digest := strings.Repeat("a", 64)
	if e = currentStageTmp(l); e != nil {
		t.Fatal(e)
	}
	if st, e := os.Stat(filepath.Join(root, currentSwapWork, "opt/tmp")); e != nil || st.Mode() != os.ModeDir|os.ModeSticky|0777 {
		t.Fatal(st, e)
	}
	if e = currentContentSeal(ctx, l, key, digest, currentContentFixtureDigest); e != nil {
		t.Fatal(e)
	}
	if e = currentContentVerify(ctx, l, key, digest, false, currentContentFixtureDigest); e != nil {
		t.Fatal(e)
	}
	if e = currentSwapPrepare(f, key); e != nil {
		t.Fatal(e)
	}
	cut := errors.New("cut")
	if e = currentSwapResume(ctx, f, key, false, currentFixtureQuiescent, func(string) error { return cut }); !errors.Is(e, cut) {
		t.Fatal(e)
	}
	if e = currentContentVerify(ctx, l, key, digest, false, currentContentFixtureDigest); e != nil {
		t.Fatal(e)
	}
	if e = currentSwapResume(ctx, f, key, false, currentFixtureQuiescent, nil); e != nil {
		t.Fatal(e)
	}
	if e = currentContentVerify(ctx, l, key, digest, true, currentContentFixtureDigest); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "bin/data"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = currentContentVerify(ctx, l, key, digest, true, currentContentFixtureDigest); e == nil {
		t.Fatal("tampering accepted")
	}
}
func TestCurrentContentRejectsUnsealedName(t *testing.T) {
	root, f, key := currentSwapFixture(t)
	ctx := context.Background()
	l, e := currentSwapOpenLayout(f)
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	digest := strings.Repeat("a", 64)
	if e = currentContentSeal(ctx, l, key, digest, currentContentFixtureDigest); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, currentSwapWork, "opt/foreign"), []byte("unexpected"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = currentContentVerify(ctx, l, key, digest, false, currentContentFixtureDigest); e == nil {
		t.Fatal("unsealed file accepted")
	}
}

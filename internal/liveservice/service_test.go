package liveservice

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var base = []byte("export const value = 1;\n")
var replacement = []byte("export const value = 2;\n")

const assetPath = "_app/immutable/chunks/example.js"

func fixture(now time.Time) Feed {
	return Feed{Schema: 1, Revision: 1, IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Entries: []Entry{
		{ID: "INC-001", Type: "WARNING", Title: Text{RU: "Проблема"}, Message: Text{EN: "Example incident"}, Target: Target{Channels: []string{"beta"}}},
		{ID: "HF-001", Type: "HOTFIX", Title: Text{EN: "Example hotfix"}, Message: Text{EN: "Example fix"}, Target: Target{Channels: []string{"beta"}, Architectures: []string{"mipsel-3.4"}, Module: "core", Versions: []string{"1.1.0~beta.3"}}, Assets: []Asset{{Path: assetPath, OriginalSHA256: Digest(base), Content: replacement}}},
	}}
}
func device() Device {
	return Device{Channel: "beta", Architecture: "mipsel-3.4", Versions: map[string]string{"core": "1.1.0-beta.3"}}
}
func signed(t *testing.T, k ed25519.PrivateKey, f Feed) []byte {
	t.Helper()
	b, err := Sign(k, f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func setup(t *testing.T) (*Service, ed25519.PrivateKey, *time.Time, *Device, *[]byte) {
	t.Helper()
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	d := device()
	b := base
	s := New(Config{PublicKey: pub, StatePath: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, Device: func() Device { return d }, ReadAsset: func(context.Context, string, string) ([]byte, error) { return b, nil }})
	f := fixture(now)
	if err := s.accept(signed(t, key, f), f); err != nil {
		t.Fatal(err)
	}
	return s, key, &now, &d, &b
}
func TestSignatureAndTarget(t *testing.T) {
	pub, k, _ := ed25519.GenerateKey(rand.Reader)
	f := fixture(time.Now())
	raw := signed(t, k, f)
	got, err := Verify(pub, raw)
	if err != nil || len(got.Entries) != 2 {
		t.Fatal(err)
	}
	var e Envelope
	_ = json.Unmarshal(raw, &e)
	e.Payload[3] ^= 1
	tampered, _ := json.Marshal(e)
	if _, err = Verify(pub, tampered); err == nil {
		t.Fatal("tamper accepted")
	}
	for _, a := range []string{"aarch64-3.10", "mips-3.4", "mipsel-3.4"} {
		d := device()
		d.Architecture = a
		if got.Entries[1].Target.Matches(d) != (a == "mipsel-3.4") {
			t.Fatal(a)
		}
	}
	d := device()
	d.Channel = "stable"
	if got.Entries[1].Target.Matches(d) {
		t.Fatal("wrong channel")
	}
}
func TestUnsafeAssetsRejected(t *testing.T) {
	for _, p := range []string{"/opt/bin/routerforge", "_app/immutable/../bad.js", "_app/immutable/foo.sh", "_app/immutable/foo.html", "_app/immutable//bad.js", "_app/immutable/foo%2e.js", "/api/auth/config"} {
		f := fixture(time.Now())
		f.Entries[1].Assets[0].Path = p
		if f.Validate() == nil {
			t.Fatal(p)
		}
	}
	if !AssetPath("monitoring", "/v1/ui/assets/index-ABC.js") || AssetPath("third-party", "/v1/ui/assets/index.js") {
		t.Fatal("module path rules")
	}
}
func TestManualApplyRollbackAndPersistence(t *testing.T) {
	s, _, _, _, _ := setup(t)
	ctx := context.Background()
	if s.Status().Preferences.Policy != "manual" {
		t.Fatal("default policy")
	}
	if _, ok := s.Candidate("core", assetPath); ok {
		t.Fatal("unexpected automatic install")
	}
	if err := s.Apply(ctx, "HF-001"); err != nil {
		t.Fatal(err)
	}
	a, ok := s.Candidate("core", assetPath)
	if !ok {
		t.Fatal("no overlay")
	}
	if b, ok := a.Replacement(base); !ok || string(b) != string(replacement) {
		t.Fatal("wrong bytes")
	}
	if _, ok := a.Replacement([]byte("wrong")); ok {
		t.Fatal("base mismatch accepted")
	}
	restarted := New(s.cfg)
	if _, ok := restarted.Candidate("core", assetPath); !ok {
		t.Fatal("not persisted")
	}
	if err := restarted.Rollback("HF-001"); err != nil {
		t.Fatal(err)
	}
	if _, ok := restarted.Candidate("core", assetPath); ok {
		t.Fatal("rollback failed")
	}
	if len(restarted.Status().History) != 2 {
		t.Fatal("history")
	}
}
func TestApplyFailsOnWrongBase(t *testing.T) {
	s, _, _, _, b := setup(t)
	*b = []byte("different")
	if s.Apply(context.Background(), "HF-001") == nil {
		t.Fatal("wrong base accepted")
	}
	if s.Status().Items[1].Applied {
		t.Fatal("mutated on failure")
	}
}
func TestAutoOptInAndRollback(t *testing.T) {
	s, _, _, _, _ := setup(t)
	ctx := context.Background()
	s.applyAutomatic(ctx)
	if s.Status().Items[1].Applied {
		t.Fatal("auto without permission")
	}
	if err := s.SetPreferences(Preferences{true, true, "auto"}); err != nil {
		t.Fatal(err)
	}
	s.applyAutomatic(ctx)
	if !s.Status().Items[1].Applied {
		t.Fatal("auto not applied")
	}
	if err := s.Rollback("HF-001"); err != nil {
		t.Fatal(err)
	}
	s.applyAutomatic(ctx)
	if s.Status().Items[1].Applied {
		t.Fatal("reapplied rolled back fix")
	}
	if err := s.SetPreferences(Preferences{true, true, "notify"}); err != nil {
		t.Fatal(err)
	}
	if s.Apply(ctx, "HF-001") == nil {
		t.Fatal("notify-only apply")
	}
}
func TestReplayExpiryAndWithdrawal(t *testing.T) {
	s, k, now, _, _ := setup(t)
	if err := s.Apply(context.Background(), "HF-001"); err != nil {
		t.Fatal(err)
	}
	f := fixture(*now)
	f.Revision = 2
	f.Entries = f.Entries[:1]
	if err := s.accept(signed(t, k, f), f); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Candidate("core", assetPath); ok {
		t.Fatal("withdrawal failed")
	}
	if got := s.Status().History[1].Action; got != "withdrawn" {
		t.Fatalf("withdrawal history: %s", got)
	}
	old := fixture(*now)
	if s.accept(signed(t, k, old), old) == nil {
		t.Fatal("replay accepted")
	}
	f.Entries = nil
	if s.accept(signed(t, k, f), f) == nil {
		t.Fatal("reused revision accepted")
	}
	old.Revision = 3
	*now = now.Add(2 * time.Hour)
	if s.accept(signed(t, k, old), old) == nil {
		t.Fatal("expired accepted")
	}
}
func TestOfflineAndVersionUpgrade(t *testing.T) {
	s, _, now, d, _ := setup(t)
	if err := s.Apply(context.Background(), "HF-001"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Hour)
	if !s.Status().Stale {
		t.Fatal("stale status")
	}
	if _, ok := s.Candidate("core", assetPath); !ok {
		t.Fatal("offline removed active patch")
	}
	d.Versions["core"] = "1.1.0-beta.4"
	if _, ok := s.Candidate("core", assetPath); ok {
		t.Fatal("incompatible patch")
	}
	if len(s.Status().Items) != 1 {
		t.Fatal("version filtering")
	}
	if len(s.state.Applied) != 0 {
		t.Fatal("not retired")
	}
	if got := s.Status().History[1].Action; got != "incompatible" {
		t.Fatalf("unknown upgrade must not imply integration: %s", got)
	}
}

func TestRetirementReasons(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"native", "integrated"}, {"unknown", "incompatible"},
		{"changed", "superseded"}, {"withdrawn", "withdrawn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, key, now, d, _ := setup(t)
			if err := s.Apply(context.Background(), "HF-001"); err != nil {
				t.Fatal(err)
			}
			identity := s.feed.Entries[1].Identity()
			s.cfg.IntegratedCoreFixes = map[string]string{"HF-001": identity}
			switch tc.name {
			case "native":
				d.Versions["core"] = "1.1.0-beta.4"
			case "unknown":
				s.cfg.IntegratedCoreFixes["HF-001"] = Digest([]byte("different fix"))
				d.Versions["core"] = "1.1.0-beta.4"
			case "changed", "withdrawn":
				f := fixture(*now)
				f.Revision = 2
				if tc.name == "changed" {
					f.Entries[1].Message.EN = "Replacement entry"
				} else {
					f.Entries = f.Entries[:1]
				}
				if err := s.accept(signed(t, key, f), f); err != nil {
					t.Fatal(err)
				}
			}
			status := s.Status()
			if len(status.History) != 2 || status.History[1].Action != tc.want {
				t.Fatalf("history = %+v", status.History)
			}
			if _, ok := s.Candidate("core", assetPath); ok {
				t.Fatal("retired overlay still active")
			}
			reopened := New(s.cfg).Status()
			if !reflect.DeepEqual(reopened.History, status.History) {
				t.Fatal("history changed after restart")
			}
		})
	}
}

func TestLegacyHistoryPreserved(t *testing.T) {
	s, _, now, _, _ := setup(t)
	n := s.clone()
	record(&n, "RF-LS02-BELL-001", "retired", *now)
	if err := s.save(n); err != nil {
		t.Fatal(err)
	}
	s.cfg.IntegratedCoreFixes = NativeCoreFixes()
	status := New(s.cfg).Status()
	if len(status.History) != 1 || status.History[0].Action != "retired" {
		t.Fatalf("legacy history rewritten: %+v", status.History)
	}
	if !reflect.DeepEqual(status.IntegratedCoreFixes, []string{"RF-LS02-BELL-001"}) {
		t.Fatalf("native integration metadata: %v", status.IntegratedCoreFixes)
	}
}
func TestFetchETagAndCache(t *testing.T) {
	pub, k, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	raw := signed(t, k, fixture(now))
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("ETag", `"1"`)
			_, _ = w.Write(raw)
			return
		}
		if r.Header.Get("If-None-Match") != `"1"` {
			t.Error("missing conditional GET")
		}
		w.WriteHeader(304)
	}))
	defer server.Close()
	s := New(Config{PublicKey: pub, StatePath: filepath.Join(t.TempDir(), "state"), URL: server.URL, Now: func() time.Time { return now }, Device: device, ReadAsset: func(context.Context, string, string) ([]byte, error) { return nil, errors.New("not available") }})
	s.Refresh(context.Background())
	s.Refresh(context.Background())
	if calls != 1 || s.Status().Revision != 1 {
		t.Fatal("refresh")
	}
	now = now.Add(31 * time.Second)
	s.Refresh(context.Background())
	if calls != 2 || s.Status().Stale {
		t.Fatal("ETag")
	}
	server.Close()
	now = now.Add(31 * time.Second)
	s.Refresh(context.Background())
	if !s.Status().Stale || len(s.Status().Items) != 2 {
		t.Fatal("offline cache")
	}
}
func TestPublishedFeed(t *testing.T) {
	public, err := os.ReadFile("../../components/core/embedded/live-service-public-key.txt")
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(public)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../live-service/feed.json")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Verify(ed25519.PublicKey(key), raw)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../live-service/source.json")
	if err != nil {
		t.Fatal(err)
	}
	var source struct {
		Entries []Entry `json:"entries"`
	}
	if err := decode(b, &source); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.Entries, source.Entries) {
		t.Fatal("source and signed publication differ")
	}
	for _, e := range f.Entries {
		if identity, ok := NativeCoreFixes()[e.ID]; ok && (e.Target.Module != "core" || e.Type != "HOTFIX" || e.Identity() != identity) {
			t.Fatalf("native integration identity does not match signed entry %s", e.ID)
		}
	}

}

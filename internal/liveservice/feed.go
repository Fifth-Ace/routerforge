// Package liveservice verifies and selects official notifications and UI-only fixes.
package liveservice

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
)

const MaxEnvelope = 1 << 20
const MaxAsset = 256 << 10
const MaxOriginal = 4 << 20

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var versionPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.~_+-]{0,127}$`)
var filePattern = regexp.MustCompile(`^[a-zA-Z0-9_./@-]+$`)

// Envelope signs the exact decoded payload bytes, independent of JSON formatting.
type Envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}
type Text struct {
	RU string `json:"ru"`
	EN string `json:"en"`
}
type Target struct {
	Channels      []string `json:"channels,omitempty"`
	Architectures []string `json:"architectures,omitempty"`
	Module        string   `json:"module,omitempty"`
	Versions      []string `json:"versions,omitempty"`
}
type Asset struct {
	Path           string `json:"path"`
	OriginalSHA256 string `json:"original_sha256"`
	Content        []byte `json:"content"`
}
type Entry struct {
	ID      string  `json:"id"`
	Type    string  `json:"type"`
	Title   Text    `json:"title"`
	Message Text    `json:"message"`
	Target  Target  `json:"target"`
	Assets  []Asset `json:"assets,omitempty"`
}
type Feed struct {
	Schema    int       `json:"schema"`
	Revision  uint64    `json:"revision"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Entries   []Entry   `json:"entries"`
}
type Device struct {
	Channel      string
	Architecture string
	Versions     map[string]string
}

func decode(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}
func Digest(data []byte) string  { d := sha256.Sum256(data); return hex.EncodeToString(d[:]) }
func (e Entry) Identity() string { b, _ := json.Marshal(e); return Digest(b) }
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func knownModule(id string) bool {
	return contains([]string{"core", "dns", "admin", "monitoring", "network-tools", "nfqws-manager", "antiscan-manager", "port-access-manager", "crowdsec-manager", "dns-router", "profiling", "server-manager"}, id)
}
func NormalizeVersion(v string) string {
	return strings.ReplaceAll(strings.ReplaceAll(v, "-beta.", "~beta."), "-dev.", "~dev.")
}
func (t Target) Matches(d Device) bool {
	if len(t.Channels) != 0 && !contains(t.Channels, d.Channel) {
		return false
	}
	if len(t.Architectures) != 0 && !contains(t.Architectures, d.Architecture) {
		return false
	}
	if t.Module == "" {
		return len(t.Versions) == 0
	}
	v := d.Versions[t.Module]
	if v == "" {
		return false
	}
	for _, want := range t.Versions {
		if NormalizeVersion(want) == NormalizeVersion(v) {
			return true
		}
	}
	return len(t.Versions) == 0
}

// AssetPath permits only existing compiled UI resources, never arbitrary local paths,
// HTML entry points, shell scripts, binaries or API routes.
func AssetPath(module, p string) bool {
	if !knownModule(module) || len(p) > 240 || !filePattern.MatchString(p) || strings.Contains(p, "..") || strings.Contains(p, "//") || path.Clean(p) != p {
		return false
	}
	if ext := path.Ext(p); ext != ".js" && ext != ".css" {
		return false
	}
	if module == "core" {
		return strings.HasPrefix(p, "_app/immutable/")
	}
	return strings.HasPrefix(p, "/v1/ui/assets/")
}
func digestOK(v string) bool {
	b, err := hex.DecodeString(v)
	return err == nil && len(b) == 32 && strings.ToLower(v) == v
}
func validText(v Text, limit int) bool {
	return (v.RU != "" || v.EN != "") && len(v.RU) <= limit && len(v.EN) <= limit
}
func (f Feed) Validate() error {
	if f.Schema != 1 || f.Revision == 0 || f.IssuedAt.IsZero() || !f.ExpiresAt.After(f.IssuedAt) || f.ExpiresAt.Sub(f.IssuedAt) > 91*24*time.Hour || len(f.Entries) > 64 {
		return errors.New("invalid feed header")
	}
	seen := map[string]bool{}
	for _, e := range f.Entries {
		if !idPattern.MatchString(e.ID) || seen[e.ID] || !validText(e.Title, 400) || !validText(e.Message, 8192) {
			return fmt.Errorf("invalid entry %q", e.ID)
		}
		seen[e.ID] = true
		if !contains([]string{"INFO", "NOTICE", "WARNING", "CRITICAL", "HOTFIX", "RESOLVED"}, e.Type) {
			return fmt.Errorf("invalid type for %s", e.ID)
		}
		t := e.Target
		if len(t.Channels) > 3 || len(t.Architectures) > 3 || len(t.Versions) > 32 || (t.Module != "" && !knownModule(t.Module)) || (len(t.Versions) > 0 && t.Module == "") {
			return fmt.Errorf("invalid target for %s", e.ID)
		}
		for _, c := range t.Channels {
			if !contains([]string{"dev", "beta", "stable"}, c) {
				return errors.New("invalid channel")
			}
		}
		for _, a := range t.Architectures {
			if !contains([]string{"aarch64-3.10", "mips-3.4", "mipsel-3.4"}, a) {
				return errors.New("invalid architecture")
			}
		}
		for _, v := range t.Versions {
			if !versionPattern.MatchString(v) {
				return errors.New("invalid version")
			}
		}
		if e.Type != "HOTFIX" {
			if len(e.Assets) != 0 {
				return errors.New("assets require HOTFIX")
			}
			continue
		}
		if t.Module == "" || len(t.Versions) == 0 || len(t.Channels) == 0 || len(t.Architectures) == 0 || len(e.Assets) == 0 || len(e.Assets) > 8 {
			return fmt.Errorf("exact patch target required for %s", e.ID)
		}
		files := map[string]bool{}
		for _, a := range e.Assets {
			if !AssetPath(t.Module, a.Path) || files[a.Path] || !digestOK(a.OriginalSHA256) || len(a.Content) == 0 || len(a.Content) > MaxAsset {
				return fmt.Errorf("invalid patch asset for %s", e.ID)
			}
			files[a.Path] = true
		}
	}
	return nil
}
func Verify(public ed25519.PublicKey, raw []byte) (Feed, error) {
	var f Feed
	var e Envelope
	if len(raw) > MaxEnvelope || len(public) != ed25519.PublicKeySize {
		return f, errors.New("invalid feed size or public key")
	}
	if err := decode(raw, &e); err != nil {
		return f, err
	}
	if !ed25519.Verify(public, e.Payload, e.Signature) {
		return f, errors.New("invalid feed signature")
	}
	if err := decode(e.Payload, &f); err != nil {
		return f, err
	}
	return f, f.Validate()
}
func (f Feed) Fresh(now time.Time) bool {
	return f.Revision > 0 && !f.IssuedAt.After(now.Add(10*time.Minute)) && now.Before(f.ExpiresAt)
}
func Sign(private ed25519.PrivateKey, f Feed) ([]byte, error) {
	if len(private) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid signing key")
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(Envelope{Payload: payload, Signature: ed25519.Sign(private, payload)})
	if err == nil && len(out) > MaxEnvelope {
		return nil, errors.New("feed exceeds size limit")
	}
	return out, err
}

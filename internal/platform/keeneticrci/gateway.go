package keeneticrci

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const GatewayStateRelative = "var/lib/routerforge/native-gateway"

var gatewayID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)
var GatewayCapabilities = []string{"interfaces.read", "policies.read", "dns.resolvers.read", "mesh.read", "mesh.control"}
var ErrGatewayInvalid = errors.New("invalid integration request")
var ErrGatewayStore = errors.New("integration registry unavailable")
var ErrGatewayConflict = errors.New("integration already exists or does not exist")

type GatewayManifest struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      int      `json:"api_version"`
	Capabilities []string `json:"capabilities"`
}
type GatewayIntegration struct {
	GatewayManifest
	Grants []string `json:"grants"`
	Active bool     `json:"active"`
}
type gatewayRecord struct {
	GatewayIntegration
	Digest string `json:"digest,omitempty"`
}
type GatewayAction struct {
	Action   string           `json:"action"`
	ID       string           `json:"id,omitempty"`
	Manifest *GatewayManifest `json:"manifest,omitempty"`
	Grants   []string         `json:"grants,omitempty"`
}
type GatewayResult struct {
	Integrations []GatewayIntegration `json:"integrations"`
	Token        string               `json:"token,omitempty"`
	OpenAccess   bool                 `json:"open_access"`
}
type GatewayRegistry struct {
	Dir string
	mu  sync.Mutex
}

func containsGrant(a []string, v string) bool {
	for _, s := range a {
		if s == v {
			return true
		}
	}
	return false
}
func validGrants(a, allowed []string) bool {
	if len(a) > len(allowed) {
		return false
	}
	seen := map[string]bool{}
	for _, s := range a {
		if seen[s] || !containsGrant(allowed, s) {
			return false
		}
		seen[s] = true
	}
	return true
}
func validManifest(m GatewayManifest) bool {
	return gatewayID.MatchString(m.ID) && strings.TrimSpace(m.Name) != "" && len(m.Name) <= 128 && !strings.ContainsAny(m.Name, "\r\n\x00") && m.Version == 1 && len(m.Capabilities) > 0 && validGrants(m.Capabilities, GatewayCapabilities)
}
func (g *GatewayRegistry) load() ([]gatewayRecord, error) {
	if err := (Store{Dir: g.Dir}).directory(false); err != nil {
		if os.IsNotExist(err) {
			return []gatewayRecord{}, nil
		}
		return nil, ErrGatewayStore
	}
	p := filepath.Join(g.Dir, "registry.json")
	st, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return []gatewayRecord{}, nil
	}
	if err != nil || !st.Mode().IsRegular() || !ownedByProcess(st) || st.Mode().Perm()&0077 != 0 || st.Size() > 256*1024 {
		return nil, ErrGatewayStore
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, ErrGatewayStore
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) {
		return nil, ErrGatewayStore
	}
	dec := json.NewDecoder(io.LimitReader(f, 256*1024+1))
	dec.DisallowUnknownFields()
	var rows []gatewayRecord
	if dec.Decode(&rows) != nil || dec.Decode(new(any)) != io.EOF || rows == nil || len(rows) > 128 {
		return nil, ErrGatewayStore
	}
	seen := map[string]bool{}
	for _, r := range rows {
		b, e := hex.DecodeString(r.Digest)
		if !validManifest(r.GatewayManifest) || seen[r.ID] || !validGrants(r.Grants, r.Capabilities) || (r.Active && (e != nil || len(b) != 32 || len(r.Grants) == 0)) || (!r.Active && (r.Digest != "" || len(r.Grants) != 0)) {
			return nil, ErrGatewayStore
		}
		seen[r.ID] = true
	}
	return rows, nil
}
func (g *GatewayRegistry) save(rows []gatewayRecord) error {
	if (Store{Dir: g.Dir}).directory(true) != nil {
		return ErrGatewayStore
	}
	f, e := os.CreateTemp(g.Dir, ".registry-")
	if e != nil {
		return ErrGatewayStore
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if json.NewEncoder(f).Encode(rows) != nil || f.Sync() != nil || f.Close() != nil || os.Rename(f.Name(), filepath.Join(g.Dir, "registry.json")) != nil {
		return ErrGatewayStore
	}
	return nil
}
func publicGateway(rows []gatewayRecord) GatewayResult {
	out := GatewayResult{Integrations: make([]GatewayIntegration, 0, len(rows))}
	for _, r := range rows {
		out.Integrations = append(out.Integrations, r.GatewayIntegration)
	}
	return out
}

// openAccess is a persisted, opt-in mode in the same private directory as the registry.
// A missing marker means managed access, including on first install or restore.
func (g *GatewayRegistry) openAccess() (bool, error) {
	if err := (Store{Dir: g.Dir}).directory(false); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, ErrGatewayStore
	}
	st, err := os.Lstat(filepath.Join(g.Dir, "open-access"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !st.Mode().IsRegular() || !ownedByProcess(st) || st.Mode().Perm()&0077 != 0 || st.Size() != 0 {
		return false, ErrGatewayStore
	}
	return true, nil
}
func (g *GatewayRegistry) setOpenAccess(enabled bool) error {
	current, err := g.openAccess()
	if err != nil {
		return err
	}
	if current == enabled {
		return nil
	}
	path := filepath.Join(g.Dir, "open-access")
	if !enabled {
		if os.Remove(path) != nil {
			return ErrGatewayStore
		}
		return nil
	}
	if (Store{Dir: g.Dir}).directory(true) != nil {
		return ErrGatewayStore
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrGatewayStore
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(path)
		return ErrGatewayStore
	}
	return nil
}
func (g *GatewayRegistry) List() (GatewayResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, e := g.load()
	if e != nil {
		return GatewayResult{}, e
	}
	out := publicGateway(r)
	out.OpenAccess, e = g.openAccess()
	return out, e
}
func (g *GatewayRegistry) Apply(a GatewayAction) (GatewayResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rows, e := g.load()
	if e != nil {
		return GatewayResult{}, e
	}
	open, e := g.openAccess()
	if e != nil {
		return GatewayResult{}, e
	}
	if a.Action == "enable_open_access" || a.Action == "disable_open_access" {
		if a.ID != "" || a.Manifest != nil || len(a.Grants) != 0 {
			return GatewayResult{}, ErrGatewayInvalid
		}
		enabled := a.Action == "enable_open_access"
		if e := g.setOpenAccess(enabled); e != nil {
			return GatewayResult{}, e
		}
		out := publicGateway(rows)
		out.OpenAccess = enabled
		return out, nil
	}
	var token string
	i := -1
	for j, r := range rows {
		if r.ID == a.ID {
			i = j
			break
		}
	}
	if a.Action == "register" || a.Action == "register_and_grant" {
		if a.Manifest == nil || a.ID != "" || !validManifest(*a.Manifest) || len(rows) >= 128 {
			return GatewayResult{}, ErrGatewayInvalid
		}
		if (a.Action == "register" && len(a.Grants) != 0) || (a.Action == "register_and_grant" && (len(a.Grants) == 0 || !validGrants(a.Grants, a.Manifest.Capabilities))) {
			return GatewayResult{}, ErrGatewayInvalid
		}
		for _, r := range rows {
			if r.ID == a.Manifest.ID {
				return GatewayResult{}, ErrGatewayConflict
			}
		}
		rows = append(rows, gatewayRecord{GatewayIntegration: GatewayIntegration{GatewayManifest: *a.Manifest, Grants: []string{}}})
		if a.Action == "register_and_grant" {
			r := &rows[len(rows)-1]
			r.Grants = a.Grants
			token, e = issueGatewayToken(r)
			if e != nil {
				return GatewayResult{}, e
			}
		}
	} else {
		if a.Manifest != nil || !gatewayID.MatchString(a.ID) || (a.Action != "grant" && len(a.Grants) != 0) {
			return GatewayResult{}, ErrGatewayInvalid
		}
		if i < 0 {
			return GatewayResult{}, ErrGatewayConflict
		}
		r := &rows[i]
		switch a.Action {
		case "grant":
			if len(a.Grants) == 0 || !validGrants(a.Grants, r.Capabilities) {
				return GatewayResult{}, ErrGatewayInvalid
			}
			r.Grants = a.Grants
		case "rotate":
			if !r.Active {
				return GatewayResult{}, ErrGatewayInvalid
			}
		case "revoke":
			r.Active = false
			r.Digest = ""
			r.Grants = []string{}
		case "remove":
			rows = append(rows[:i], rows[i+1:]...)
		default:
			return GatewayResult{}, ErrGatewayInvalid
		}
		if a.Action == "grant" || a.Action == "rotate" {
			token, e = issueGatewayToken(r)
			if e != nil {
				return GatewayResult{}, e
			}
		}
	}
	if e := g.save(rows); e != nil {
		return GatewayResult{}, e
	}
	out := publicGateway(rows)
	out.Token = token
	out.OpenAccess = open
	return out, nil
}

func issueGatewayToken(r *gatewayRecord) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", ErrGatewayStore
	}
	token := hex.EncodeToString(b)
	d := sha256.Sum256([]byte(token))
	r.Digest = hex.EncodeToString(d[:])
	r.Active = true
	return token, nil
}

// Authorize reads the current registry under the same lock as revoke/rotate.
func (g *GatewayRegistry) Authorize(token, capability string) (id string, allowed bool, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	open, e := g.openAccess()
	if e != nil {
		return "", false, e
	}
	if open {
		return "local-open-access", containsGrant(GatewayCapabilities, capability), nil
	}
	if len(token) != 64 {
		return "", false, nil
	}
	if _, e := hex.DecodeString(token); e != nil {
		return "", false, nil
	}
	d := sha256.Sum256([]byte(token))
	rows, e := g.load()
	if e != nil {
		return "", false, e
	}
	for _, r := range rows {
		if !r.Active {
			continue
		}
		b, _ := hex.DecodeString(r.Digest)
		if subtle.ConstantTimeCompare(d[:], b) == 1 {
			return r.ID, containsGrant(r.Grants, capability), nil
		}
	}
	return "", false, nil
}

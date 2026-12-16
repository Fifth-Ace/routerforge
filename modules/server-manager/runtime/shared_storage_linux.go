package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

// Common profiles are independent of their source server and stored only in
// the existing root-private encrypted vault family, never in the browser.
type sharedSFTP struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Auth        string `json:"auth"`
	Fingerprint string `json:"fingerprint"`
	Secret      string `json:"secret,omitempty"`
}
type sharedProfile struct {
	ID          string     `json:"id"`
	Source      string     `json:"source"`
	SourceName  string     `json:"sourceName"`
	Profile     string     `json:"profile"`
	Label       string     `json:"label"`
	Path        string     `json:"path"`
	Credentials sharedSFTP `json:"credentials"`
}
type sharedPublic struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	SourceName  string `json:"sourceName"`
	Profile     string `json:"profile"`
	Label       string `json:"label"`
	Path        string `json:"path"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Auth        string `json:"auth"`
	Fingerprint string `json:"fingerprint"`
}
type sharedEnvelope struct {
	Version    int    `json:"version"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}
type sharedSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type remoteStorageProfile struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	Backend    string     `json:"backend"`
	Format     string     `json:"format"`
	Repository string     `json:"repository"`
	SFTP       sharedSFTP `json:"sftp"`
}

var sharedProfileID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$`)
var sharedPath = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
var sharedHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
var sharedUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,127}$`)
var sharedFingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

func sharedID(source, profile string) string {
	h := sha256.Sum256([]byte(source + "\x00" + profile))
	x := hex.EncodeToString(h[:16])
	return x[:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:32]
}
func validSharedPath(p string) bool {
	if !sharedPath.MatchString(p) || len(p) > 460 || p == "/" {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}
func validSharedSFTP(c sharedSFTP, secret bool) bool {
	if !sharedHost.MatchString(c.Host) || strings.Contains(c.Host, "..") || strings.HasSuffix(c.Host, ".") || c.Port < 1 || c.Port > 65535 || !sharedUser.MatchString(c.Username) || !sharedFingerprint.MatchString(c.Fingerprint) || (c.Auth != "password" && c.Auth != "key") {
		return false
	}
	if !secret {
		return c.Secret == ""
	}
	if len(c.Secret) == 0 || len(c.Secret) > 16000 || strings.ContainsRune(c.Secret, 0) {
		return false
	}
	if c.Auth == "password" {
		return len(c.Secret) <= 1024 && !strings.ContainsAny(c.Secret, "\r\n")
	}
	return strings.HasPrefix(c.Secret, "-----BEGIN ") && strings.Contains(strings.SplitN(c.Secret, "\n", 2)[0], "PRIVATE KEY-----")
}
func (p sharedProfile) valid() bool {
	return rfsID.MatchString(p.Source) && sharedProfileID.MatchString(p.Profile) && p.ID == sharedID(p.Source, p.Profile) && len(p.Label) > 0 && len(p.Label) <= 320 && len(p.SourceName) <= 640 && validSharedPath(p.Path) && validSharedSFTP(p.Credentials, true)
}
func (p sharedProfile) public() sharedPublic {
	c := p.Credentials
	return sharedPublic{p.ID, p.Source, p.SourceName, p.Profile, p.Label, p.Path, c.Host, c.Port, c.Username, c.Auth, c.Fingerprint}
}
func (m *monitor) sharedStore() credentialStore {
	return credentialStore{dir: m.credentials.dir + "-shared-storage"}
}
func sharedAAD(id string) []byte { return []byte("routerforge:shared-storage:v1\x00" + id) }

const sharedRecordLimit = 96 * 1024

func saveShared(v credentialStore, p sharedProfile) error {
	if !p.valid() {
		return errCredential
	}
	vaultMu.Lock()
	defer vaultMu.Unlock()
	if v.directory(true) != nil {
		return errCredential
	}
	path, e := v.path(p.ID)
	if e != nil {
		return e
	}
	key, e := v.vaultKey(true)
	if e != nil {
		return e
	}
	a, e := vaultCipher(key)
	if e != nil {
		return e
	}
	nonce := make([]byte, a.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		return e
	}
	plain, e := json.Marshal(p)
	if e != nil {
		return e
	}
	raw, e := json.Marshal(sharedEnvelope{1, nonce, a.Seal(nil, nonce, plain, sharedAAD(p.ID))})
	if e != nil || len(raw) > sharedRecordLimit {
		return errCredential
	}
	return writePrivate(v.dir, path, raw)
}
func loadSharedLocked(v credentialStore, id string) (sharedProfile, error) {
	var p sharedProfile
	path, e := v.path(id)
	if e != nil || v.directory(false) != nil {
		return p, errCredential
	}
	raw, e := readPrivate(path, sharedRecordLimit)
	if e != nil {
		return p, e
	}
	var env sharedEnvelope
	if strictJSON(bytes.NewReader(raw), &env) != nil || env.Version != 1 {
		return p, errCredential
	}
	key, e := v.vaultKey(false)
	if e != nil {
		return p, e
	}
	a, e := vaultCipher(key)
	if e != nil || len(env.Nonce) != a.NonceSize() {
		return p, errCredential
	}
	plain, e := a.Open(nil, env.Nonce, env.Ciphertext, sharedAAD(id))
	if e != nil || strictJSON(bytes.NewReader(plain), &p) != nil || p.ID != id || !p.valid() {
		return sharedProfile{}, errCredential
	}
	return p, nil
}
func loadShared(v credentialStore, id string) (sharedProfile, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	return loadSharedLocked(v, id)
}
func listShared(v credentialStore) ([]sharedPublic, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()
	out := []sharedPublic{}
	if _, e := os.Lstat(v.dir); os.IsNotExist(e) {
		return out, nil
	}
	if v.directory(false) != nil {
		return nil, errCredential
	}
	entries, e := os.ReadDir(v.dir)
	if e != nil {
		return nil, e
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if id == entry.Name() || !rfsID.MatchString(id) {
			continue
		}
		p, e := loadSharedLocked(v, id)
		if e != nil {
			return nil, e
		}
		out = append(out, p.public())
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Label < out[j].Label || out[i].Label == out[j].Label && out[i].ID < out[j].ID
	})
	return out, nil
}
func sharedResult(v any) managementResult {
	raw, e := json.Marshal(v)
	if e != nil {
		return managementError("SHARED_STORAGE_RESPONSE_INVALID", false)
	}
	return managementResult{OK: true, Result: raw}
}
func sharedName(s contract.State, id string) string {
	p, e := project(s)
	if e == nil {
		for _, d := range p.Devices {
			for _, c := range d.Connections {
				if c.ID == id {
					return d.Name
				}
			}
		}
	}
	return ""
}
func (m *monitor) sharedSources(s contract.State) []sharedSource {
	out := []sharedSource{}
	p, e := project(s)
	if e != nil {
		return out
	}
	for _, d := range p.Devices {
		for _, c := range d.Connections {
			if c.AdapterID == "rfs-api" && m.managementConfigured(s, c.ID) {
				out = append(out, sharedSource{c.ID, d.Name})
			}
		}
	}
	return out
}
func remoteShared(p remoteStorageProfile, source, name string) (sharedProfile, bool) {
	parts := strings.SplitN(p.Repository, ":", 3)
	if p.Backend != "sftp" || p.Format != "rff" || !sharedProfileID.MatchString(p.ID) || len(parts) != 3 || parts[0] != "sftp" || !validSharedPath(parts[2]) || !validSharedSFTP(p.SFTP, false) {
		return sharedProfile{}, false
	}
	label := p.Label
	if label == "" {
		label = p.ID
	}
	return sharedProfile{ID: sharedID(source, p.ID), Source: source, SourceName: name, Profile: p.ID, Label: label, Path: parts[2], Credentials: p.SFTP}, true
}
func sharedRequest(ctx context.Context, b binding, token string, v any) managementResult {
	raw, e := json.Marshal(v)
	if e != nil {
		return managementError("SHARED_STORAGE_REQUEST_INVALID", false)
	}
	return managementCall(ctx, b, token, raw)
}
func (m *monitor) sharedAction(s contract.State, b binding, token string, raw []byte, action string, r *http.Request) managementResult {
	return m.sharedActionWith(s, b, token, raw, action, r, sharedRequest)
}

func (m *monitor) sharedActionWith(s contract.State, b binding, token string, raw []byte, action string, r *http.Request, call func(context.Context, binding, string, any) managementResult) managementResult {
	ctx := r.Context()
	v := m.sharedStore()
	bad := func() managementResult { return managementError("SHARED_STORAGE_REQUEST_INVALID", false) }
	switch action {
	case "shared-storage-list":
		var a struct {
			Action string `json:"action"`
		}
		if strictJSON(bytes.NewReader(raw), &a) != nil {
			return bad()
		}
		rows, e := listShared(v)
		if e != nil {
			return managementError("SHARED_STORAGE_VAULT_UNAVAILABLE", false)
		}
		return sharedResult(map[string]any{"profiles": rows, "sources": m.sharedSources(s)})
	case "shared-storage-source", "shared-storage-import":
		var a struct {
			Action  string `json:"action"`
			Source  string `json:"source"`
			Profile string `json:"profile,omitempty"`
		}
		if strictJSON(bytes.NewReader(raw), &a) != nil || !rfsID.MatchString(a.Source) || action == "shared-storage-source" && a.Profile != "" || action == "shared-storage-import" && !sharedProfileID.MatchString(a.Profile) {
			return bad()
		}
		source, ok := managementBinding(s, a.Source)
		if !ok {
			return managementError("SHARED_STORAGE_SOURCE_UNAVAILABLE", false)
		}
		st, e := m.managementStore().load(source)
		if e != nil {
			return managementError("SHARED_STORAGE_SOURCE_UNAVAILABLE", false)
		}
		name := sharedName(s, a.Source)
		if action == "shared-storage-source" {
			res := call(ctx, source, st, map[string]string{"action": "profiles"})
			if !res.OK {
				return res
			}
			var list []remoteStorageProfile
			if json.Unmarshal(res.Result, &list) != nil {
				return bad()
			}
			rows := []sharedPublic{}
			for _, p := range list {
				if x, ok := remoteShared(p, a.Source, name); ok {
					rows = append(rows, x.public())
				}
			}
			return sharedResult(rows)
		}
		res := call(ctx, source, st, map[string]string{"action": "shared-storage-export", "profile": a.Profile})
		if !res.OK {
			if res.Error == "INVALID_RPC_ACTION_OR_FIELDS" || res.Error == "INVALID_RPC_ACTION" {
				return managementError("SHARED_STORAGE_SOURCE_UPDATE_REQUIRED", false)
			}
			return res
		}
		var exported struct {
			Profile remoteStorageProfile `json:"profile"`
			Secret  string               `json:"secret"`
		}
		if json.Unmarshal(res.Result, &exported) != nil || exported.Profile.ID != a.Profile {
			return bad()
		}
		p, ok := remoteShared(exported.Profile, a.Source, name)
		if !ok {
			return bad()
		}
		p.Credentials.Secret = exported.Secret
		if saveShared(v, p) != nil {
			return managementError("SHARED_STORAGE_VAULT_UNAVAILABLE", false)
		}
		return sharedResult(p.public())
	case "shared-storage-connect":
		var a struct {
			Action     string `json:"action"`
			ID         string `json:"id"`
			Profile    string `json:"profile"`
			Path       string `json:"path"`
			Initialize bool   `json:"initialize"`
		}
		if strictJSON(bytes.NewReader(raw), &a) != nil || !rfsID.MatchString(a.ID) || !sharedProfileID.MatchString(a.Profile) || !validSharedPath(a.Path) {
			return bad()
		}
		p, e := loadShared(v, a.ID)
		if e != nil {
			return managementError("SHARED_STORAGE_VAULT_UNAVAILABLE", false)
		}
		res := call(ctx, b, token, map[string]any{"action": "profile-add", "spec": map[string]any{"id": a.Profile, "backend": "sftp", "repository": a.Path, "mount": nil, "password": "", "initialize": a.Initialize, "format": "rff", "credentials": p.Credentials}})
		if !res.OK {
			return res
		}
		var remote remoteStorageProfile
		if json.Unmarshal(res.Result, &remote) != nil || remote.ID != a.Profile {
			return managementError("SHARED_STORAGE_RESPONSE_INVALID", true)
		}
		if _, ok := remoteShared(remote, b.ConnectionID, sharedName(s, b.ConnectionID)); !ok {
			return managementError("SHARED_STORAGE_RESPONSE_INVALID", true)
		}
		return sharedResult(map[string]any{"id": remote.ID, "format": "rff", "backend": "sftp", "repository": remote.Repository, "mount": nil, "sftp": remote.SFTP})
	case "shared-storage-remove":
		var a struct {
			Action string `json:"action"`
			ID     string `json:"id"`
		}
		if strictJSON(bytes.NewReader(raw), &a) != nil || !rfsID.MatchString(a.ID) {
			return bad()
		}
		if v.remove(a.ID) != nil {
			return managementError("SHARED_STORAGE_VAULT_UNAVAILABLE", false)
		}
		return sharedResult(map[string]bool{"removed": true})
	default:
		return bad() // Never forward the export action or its plaintext result to the UI.
	}
}
func (m *monitor) cacheSharedCreated(s contract.State, b binding, raw []byte, res managementResult) managementResult {
	if !res.OK {
		return res
	}
	var request struct {
		Spec struct {
			Format      string     `json:"format"`
			Backend     string     `json:"backend"`
			Credentials sharedSFTP `json:"credentials"`
		} `json:"spec"`
	}
	if json.Unmarshal(raw, &request) != nil || request.Spec.Format != "rff" || request.Spec.Backend != "sftp" || !validSharedSFTP(request.Spec.Credentials, true) {
		return res
	}
	var remote remoteStorageProfile
	if json.Unmarshal(res.Result, &remote) != nil {
		return res
	}
	p, ok := remoteShared(remote, b.ConnectionID, sharedName(s, b.ConnectionID))
	if !ok {
		return res
	}
	c := request.Spec.Credentials
	c.Host = strings.ToLower(c.Host)
	secret := c.Secret
	c.Secret = ""
	if c != p.Credentials {
		return res
	}
	p.Credentials.Secret = secret
	saved := saveShared(m.sharedStore(), p) == nil
	var row map[string]json.RawMessage
	if json.Unmarshal(res.Result, &row) != nil {
		return res
	}
	row["sharedStorageSaved"], _ = json.Marshal(saved)
	return sharedResult(row)
}

//go:build linux

package apptransaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/releasetransport"
)

const releaseBase = releasetransport.GitHubBase + "routerforge-dev/"
const legacyReleaseBase = releasetransport.LegacyBase + "routerforge-dev/"
const indexLimit = 512 << 10

type releaseEntry struct {
	Package      string `json:"package"`
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	Asset        string `json:"asset"`
	Size         int64  `json:"size_bytes"`
	Architecture string `json:"architecture"`
	URL          string `json:"url"`
	CanonicalURL string `json:"canonical_url"`
}
type releaseIndex struct {
	Schema     int            `json:"schema_version"`
	Channel    string         `json:"channel"`
	Target     string         `json:"target"`
	Commit     string         `json:"commit"`
	Components []releaseEntry `json:"components"`
}

// FreezeDevPlan accepts only an exact, trusted publisher snapshot. The caller
// must obtain it through the authenticated release transport, never from an
// HTTP request body. expectedCommit is the release commit, not the dev head.
func FreezeDevPlan(data []byte, id, expectedCommit string, selected []string) (Plan, error) {
	return FreezeReleasePlan(data, id, expectedCommit, "dev", "aarch64-3.10", selected)
}

// The requested channel and target come from the trusted Core release status.
func FreezeReleasePlan(data []byte, id, expectedCommit, channel, target string, selected []string) (Plan, error) {
	var empty Plan
	if len(data) > indexLimit || len(selected) == 0 || len(selected) > 12 {
		return empty, errors.New("invalid release selection")
	}
	var idx releaseIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return empty, err
	}
	if idx.Schema != 1 || idx.Channel != channel || idx.Target != target || !ReleasePlanTargetSupported(channel, target) || idx.Commit != expectedCommit || (len(idx.Components) != 12 && !(channel == "dev" && len(idx.Components) == 11)) {
		return empty, errors.New("unexpected official release snapshot")
	}
	all := Plan{ID: id, Channel: idx.Channel, Target: idx.Target, Commit: idx.Commit}
	entries := map[string]Package{}
	base := releasetransport.GitHubBase + "routerforge-" + channel + "/"
	legacy := releasetransport.LegacyBase + "routerforge-" + channel + "/"
	for _, e := range idx.Components {
		if e.Architecture != idx.Target || e.CanonicalURL != base+e.Asset || (e.URL != legacy+e.Asset && e.URL != base+e.Asset) {
			return empty, errors.New("unexpected release provenance")
		}
		p := Package{e.Package, e.Version, e.SHA256, e.Asset, e.Size}
		if _, ok := entries[p.Name]; ok {
			return empty, errors.New("duplicate release package")
		}
		entries[p.Name] = p
		all.Packages = append(all.Packages, p)
	}
	for name := range official {
		if _, ok := entries[name]; !ok {
			return empty, errors.New("missing required release package")
		}
	}
	if channel == "beta" {
		if _, ok := entries["routerforge-server-manager"]; !ok {
			return empty, errors.New("missing Beta Server Manager package")
		}
	}
	orderPackages(all.Packages)
	if _, err := all.Hash(); err != nil {
		return empty, err
	}
	out := all
	out.Packages = nil
	for _, n := range selected {
		p, ok := entries[n]
		if !ok {
			return empty, errors.New("unknown selected package")
		}
		out.Packages = append(out.Packages, p)
	}
	orderPackages(out.Packages)
	if _, err := out.Hash(); err != nil {
		return empty, err
	}
	return out, nil
}
func orderPackages(p []Package) {
	rank := func(n string) int {
		switch n {
		case "routerforge-profiling":
			return 1
		case "routerforge-core":
			return 2
		}
		return 0
	}
	sort.Slice(p, func(i, j int) bool {
		a, b := rank(p[i].Name), rank(p[j].Name)
		if a != b {
			return a < b
		}
		return p[i].Name < p[j].Name
	})
}
func releaseClient() *http.Client { return releasetransport.Client(65 * time.Second) }
func fetchRelease(ctx context.Context, c *http.Client, source string, limit int64, w io.Writer) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "RouterForge-AppTransaction/1")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit || resp.Uncompressed {
		return 0, errors.New("unexpected release HTTP response")
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, errors.New("release size limit exceeded")
	}
	return n, nil
}

// FetchDevPlan never accepts a user-supplied URL, and validates the entire
// official index before returning a selected immutable plan. Mirror fallback
// additionally requires the exact index bytes previously trusted by the caller.
func FetchDevPlan(ctx context.Context, id, expectedCommit string, selected []string, trustedIndex ...[]byte) (Plan, error) {
	if len(trustedIndex) > 1 {
		return Plan{}, errors.New("ambiguous trusted index")
	}
	var trusted []byte
	if len(trustedIndex) == 1 {
		trusted = trustedIndex[0]
	}
	return fetchDevPlan(ctx, releasetransport.Client(15*time.Second), id, expectedCommit, selected, trusted)
}

func fetchDevPlan(ctx context.Context, client *http.Client, id, expectedCommit string, selected []string, trustedIndex []byte) (Plan, error) {
	var last error
	for _, source := range releasetransport.Candidates("routerforge-dev", releasetransport.DevFullIndexAsset) {
		if err := ctx.Err(); err != nil {
			return Plan{}, err
		}
		var b boundedBytes
		if _, err := fetchRelease(ctx, client, source, indexLimit, &b); err != nil {
			last = err
			continue
		}
		if releasetransport.IsMirror(source) && !releasetransport.MirrorIndexMatches(b, trustedIndex) {
			return Plan{}, errors.New("Forgejo index does not match trusted snapshot")
		}
		// expectedCommit is supplied by the trusted caller, never by the mirror.
		// A successful HTTP response with mismatched provenance is not a fallback trigger.
		var idx releaseIndex
		if err := json.Unmarshal(b, &idx); err != nil || len(idx.Components) != 12 {
			return Plan{}, errors.New("unexpected full Dev release snapshot")
		}
		return FreezeDevPlan(b, id, expectedCommit, selected)
	}
	return Plan{}, fmt.Errorf("release index unavailable: %w", last)
}

// FetchInstalledDevControlPlan only accepts the official index for the
// installed release. Older rolling releases without that index fail closed.
func FetchInstalledDevControlPlan(ctx context.Context, id, installedVersion string) (Plan, error) {
	if _, err := devRevision(installedVersion); err != nil {
		return Plan{}, err
	}
	var raw boundedBytes
	if _, err := fetchRelease(ctx, releasetransport.Client(15*time.Second), releaseBase+releasetransport.DevFullIndexAsset, indexLimit, &raw); err != nil {
		return Plan{}, err
	}
	var index releaseIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return Plan{}, err
	}
	if !commit.MatchString(index.Commit) || len(index.Components) != 12 {
		return Plan{}, errors.New("invalid official Dev release")
	}
	plan, err := FreezeDevPlan(raw, id, index.Commit, []string{"routerforge-core", "routerforge-admin"})
	if err != nil {
		return Plan{}, err
	}
	for _, pkg := range plan.Packages {
		if pkg.Version != installedVersion {
			return Plan{}, errors.New("official IPKs for the installed control version are unavailable")
		}
	}
	return plan, nil
}

type boundedBytes []byte

func (b *boundedBytes) Write(p []byte) (int, error) { *b = append(*b, p...); return len(p), nil }

// Staging is per transaction, owned and private. It cannot install packages.
// The adapter retains the exact plan, rejects caller substitutions and hashes
// staged bytes again immediately before passing a verified descriptor onward.
type Staging struct {
	channel       string
	target        string
	store         *Store
	packages      map[string]Package
	downgradeFrom map[string]string
	client        *http.Client
	report        func(Package, DownloadProgress)
}

func NewStaging(dir string, p Plan) (*Staging, error) {
	if _, err := p.Hash(); err != nil {
		return nil, err
	}
	s, err := Open(dir)
	if err != nil {
		return nil, err
	}
	a := &Staging{channel: p.Channel, target: p.Target, store: s, packages: map[string]Package{}, downgradeFrom: map[string]string{}, client: releaseClient()}
	for name, from := range p.DowngradeFrom {
		a.downgradeFrom[name] = from
	}
	for _, v := range p.Packages {
		a.packages[v.Name] = v
	}
	return a, nil
}
func (a *Staging) path(p Package) (string, error) {
	if v, ok := a.packages[p.Name]; !ok || v != p {
		return "", errors.New("package not in frozen plan")
	}
	return filepath.Join(a.store.dir, p.Asset), nil
}
func (a *Staging) OpenVerified(p Package) (*os.File, error) {
	path, err := a.path(p)
	if err != nil {
		return nil, err
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	st, err := f.Stat()
	if err != nil || !privateRegular(st) || st.Size() != p.Size {
		return nil, errors.New("invalid staged asset metadata")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, p.Size+1))
	if err != nil || n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return nil, errors.New("staged asset digest mismatch")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ok = true
	return f, nil
}
func (a *Staging) Check(ctx context.Context, p Package) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := a.OpenVerified(p)
	if err != nil {
		return err
	}
	return f.Close()
}
func (a *Staging) Prepare(ctx context.Context, p Package) error {
	path, err := a.path(p)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, err = os.Lstat(path); err == nil {
		return a.Check(ctx, p)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(a.store.dir, ".asset-")
	if err != nil {
		return err
	}
	defer f.Close()
	defer os.Remove(f.Name())
	var source string
	var last error
	var progress *downloadWriter
	var httpMS, eofMS, checkMS int64
	for _, candidate := range releasetransport.Candidates("routerforge-"+a.channel, p.Asset) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		httpStarted := time.Now()
		progress = nil
		h := sha256.New()
		writer := io.MultiWriter(f, h)
		if a.report != nil {
			sourceName := "GitHub"
			if releasetransport.IsMirror(candidate) {
				sourceName = "Forgejo"
			}
			progress = &downloadWriter{w: writer, p: p, report: a.report, source: sourceName, started: httpStarted}
			progress.emit("downloading")
			writer = progress
		}
		n, err := fetchRelease(ctx, a.client, candidate, p.Size, writer)
		httpMS = time.Since(httpStarted).Milliseconds()
		eofMS = 0
		if progress != nil && !progress.lastByte.IsZero() {
			eofMS = time.Since(progress.lastByte).Milliseconds()
		}
		if err != nil {
			last = err
			continue
		}
		checkStarted := time.Now()
		if progress != nil {
			progress.emit("checking")
		}
		valid := n == p.Size && hex.EncodeToString(h.Sum(nil)) == p.SHA256
		checkMS = time.Since(checkStarted).Milliseconds()
		if !valid {
			last = fmt.Errorf("asset integrity mismatch: %s", p.Name)
			continue
		}
		source = candidate
		break
	}
	if source == "" {
		return fmt.Errorf("verified asset unavailable: %s: %w", p.Name, last)
	}
	stageStarted := time.Now()
	if progress != nil {
		progress.emit("staging")
	}
	// The normal App Center uses disposable, verified download staging.
	// A crash never resumes an install from this cache; OPKG still receives
	// a freshly checked descriptor. Keep durable journals and the older
	// non-reporting staging contract intact, but avoid forcing flash writes
	// twice per temporary IPK on the normal path.
	if a.report == nil {
		if err = f.Sync(); err != nil {
			return err
		}
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Link rather than rename: never overwrite a pre-existing path.
	if err = os.Link(f.Name(), path); err != nil {
		return err
	}
	if err = os.Remove(f.Name()); err != nil {
		return err
	}
	if a.report == nil {
		d, err := os.Open(a.store.dir)
		if err != nil {
			return err
		}
		defer d.Close()
		if err = d.Sync(); err != nil {
			return err
		}
		if err := a.Check(ctx, p); err != nil {
			return err
		}
	}
	fmt.Printf("DOWNLOAD_TIMING %s http_ms=%d eof_ms=%d check_ms=%d staging_ms=%d\n", p.Name, httpMS, eofMS, checkMS, time.Since(stageStarted).Milliseconds())
	fmt.Printf("RF_APP_TRANSACTION_DOWNLOAD: package=%s source=%s\n", p.Name, source)
	return nil
}

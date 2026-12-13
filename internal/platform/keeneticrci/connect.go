package keeneticrci

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/safety"
)

var ansi = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
var nativeError = regexp.MustCompile(`(?i)\berror(?:\[|:|\b)`)
var ErrProvision = errors.New("KeeneticOS token generation failed or is unsupported; use a manually issued token")
var ErrGenerated = errors.New("token generation may have succeeded but connection or saving failed; inspect RouterForge tokens in KeeneticOS before retrying")
var ErrReplace = errors.New("RouterForge already has a credential; explicitly replace it or check the existing connection")

// The only native mutations used here are explicitly requested by the user.
// Never run a command assembled from a browser field or a token value.
func nativeCommand(ctx context.Context, command string) ([]byte, error) {
	if command != "authentication token generate RouterForge" && command != "system configuration save" {
		return nil, ErrProvision
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd, err := safety.CommandContext(ctx, "/bin/ndmc", "-c", command)
	if err != nil {
		return nil, ErrProvision
	}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(k, "LD_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH=/lib:/usr/lib")
	b, err := cmd.CombinedOutput()
	if err != nil || len(b) > 65536 || nativeError.Match(ansi.ReplaceAll(b, nil)) {
		return nil, ErrProvision
	}
	return b, nil
}

func parseGenerated(b []byte) (string, error) {
	if nativeError.Match(ansi.ReplaceAll(b, nil)) {
		return "", ErrGenerated
	}
	lines := strings.Split(ansi.ReplaceAllString(string(b), ""), "\n")
	var token string
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "value:") {
			continue
		}
		v := strings.TrimSpace(strings.TrimPrefix(line, "value:"))
		if v == "" && i+1 < len(lines) {
			v = strings.TrimSpace(lines[i+1])
		}
		if token != "" || !validToken(v) {
			return "", ErrGenerated
		}
		token = v
	}
	if token == "" {
		return "", ErrGenerated
	}
	return token, nil
}

type Status struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source"`
	ProbeResult
}

// Manager is called under the existing Core settings mutation lock. Client
// processes only read the atomically replaced file. There is no boot-time
// generation or automatic rotation on an authentication failure.
type Manager struct {
	Store Store
	run   func(context.Context, string) ([]byte, error)
	probe func(context.Context, Credential) ProbeResult
}

func DefaultManager() Manager {
	return Manager{Store: DefaultStore(), run: nativeCommand, probe: Probe}
}

func (m Manager) status(ctx context.Context, c Credential) Status {
	s := Status{Configured: c.Token != "", Source: c.Source, ProbeResult: m.probe(ctx, c)}
	if !s.Configured {
		s.Source = "legacy"
	}
	return s
}

func (m Manager) Status(ctx context.Context) Status {
	c, err := m.Store.Load()
	if err != nil {
		return Status{Source: "unknown", ProbeResult: ProbeResult{State: "credential_error"}}
	}
	return m.status(ctx, c)
}

func (m Manager) Manual(ctx context.Context, token string) (Status, error) {
	c := Credential{Token: strings.TrimSpace(token), Source: "manual"}
	if !validCredential(c) {
		return Status{}, errors.New("invalid token format")
	}
	s := m.status(ctx, c)
	if err := checkProbe(s.ProbeResult); err != nil {
		return Status{}, err
	}
	if err := m.Store.Save(c); err != nil {
		return Status{}, err
	}
	return s, nil
}

func (m Manager) Automatic(ctx context.Context, replace bool) (Status, error) {
	old, err := m.Store.Load()
	if err != nil && !replace {
		return Status{}, err
	}
	if old.Token != "" && !replace {
		s := m.status(ctx, old)
		if s.State == "reachable" {
			return s, nil
		}
		return Status{}, ErrReplace
	}
	if err := m.Store.directory(true); err != nil {
		return Status{}, err
	}
	// Test local storage before generating a native credential.
	f, err := os.CreateTemp(m.Store.Dir, ".probe-*")
	if err != nil {
		return Status{}, ErrCredential
	}
	closeErr := f.Close()
	removeErr := os.Remove(f.Name())
	if closeErr != nil || removeErr != nil {
		return Status{}, ErrCredential
	}
	b, err := m.run(ctx, "authentication token generate RouterForge")
	if err != nil {
		return Status{}, ErrProvision
	}
	token, err := parseGenerated(b)
	if err != nil {
		return Status{}, err
	}
	c := Credential{Token: token, Source: "automatic"}
	s := m.status(ctx, c)
	if checkProbe(s.ProbeResult) != nil {
		return Status{}, ErrGenerated
	}
	if _, err := m.run(ctx, "system configuration save"); err != nil {
		return Status{}, ErrGenerated
	}
	if err := m.Store.Save(c); err != nil {
		return Status{}, ErrGenerated
	}
	return s, nil
}

func (m Manager) Forget(ctx context.Context) (Status, error) {
	if err := m.Store.Forget(); err != nil {
		return Status{}, err
	}
	return m.status(ctx, Credential{}), nil
}

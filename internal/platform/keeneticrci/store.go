package keeneticrci

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const credentialName = "credential.json"

// Credential is internal only; HTTP handlers expose a separate status type.
type Credential struct {
	Token  string `json:"token"`
	Source string `json:"source"`
}

type Store struct{ Dir string }

func DefaultStore() Store {
	return Store{Dir: filepath.Join("/opt", StateRelative)}
}

func validToken(t string) bool {
	if len(t) == 0 || len(t) > 4096 {
		return false
	}
	for _, c := range t {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("._~+/-=", c)) {
			return false
		}
	}
	return true
}

func validCredential(c Credential) bool {
	return validToken(c.Token) && (c.Source == "manual" || c.Source == "automatic")
}

// Native /opt can itself be a mount alias. The credential leaf directory and
// file must be private; do not assume all Entware ancestors are root-owned.
func (s Store) directory(create bool) error {
	if create {
		if err := os.MkdirAll(s.Dir, 0700); err != nil {
			return ErrCredential
		}
	}
	info, err := os.Lstat(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	if err != nil || !info.IsDir() || !ownedByProcess(info) || info.Mode().Perm()&0077 != 0 {
		return ErrCredential
	}
	return nil
}

func (s Store) Load() (Credential, error) {
	if err := s.directory(false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Credential{}, nil
		}
		return Credential{}, err
	}
	p := filepath.Join(s.Dir, credentialName)
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return Credential{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || !ownedByProcess(info) || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		return Credential{}, ErrCredential
	}
	f, err := os.Open(p)
	if err != nil {
		return Credential{}, ErrCredential
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return Credential{}, ErrCredential
	}
	b, err := io.ReadAll(io.LimitReader(f, 8193))
	var c Credential
	if err != nil || len(b) > 8192 || json.Unmarshal(b, &c) != nil || !validCredential(c) {
		return Credential{}, ErrCredential
	}
	return c, nil
}

func validCredentialRef(ref string) bool {
	if len(ref) < 1 || len(ref) > 64 {
		return false
	}
	for _, c := range ref {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// LoadNamed/SaveNamed use the existing private Keenetic credential vault for
// remote RCI references; they do not create a second secret store.
func (s Store) LoadNamed(ref string) (Credential, error) {
	if !validCredentialRef(ref) || s.directory(false) != nil {
		return Credential{}, ErrCredential
	}
	p := filepath.Join(s.Dir, ref+".json")
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return Credential{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || !ownedByProcess(info) || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		return Credential{}, ErrCredential
	}
	b, err := os.ReadFile(p)
	var c Credential
	if err != nil || json.Unmarshal(b, &c) != nil || !validCredential(c) {
		return Credential{}, ErrCredential
	}
	return c, nil
}

func (s Store) SaveNamed(ref string, c Credential) error {
	if !validCredentialRef(ref) || !validCredential(c) || s.directory(true) != nil {
		return ErrCredential
	}
	f, err := os.CreateTemp(s.Dir, ".remote-credential-*")
	if err != nil {
		return ErrCredential
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		err = json.NewEncoder(f).Encode(c)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil || os.Rename(name, filepath.Join(s.Dir, ref+".json")) != nil {
		return ErrCredential
	}
	return nil
}

func (s Store) Save(c Credential) error {
	if !validCredential(c) || s.directory(true) != nil {
		return ErrCredential
	}
	f, err := os.CreateTemp(s.Dir, ".credential-*")
	if err != nil {
		return ErrCredential
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := json.NewEncoder(f).Encode(c); err != nil {
		return ErrCredential
	}
	if f.Sync() != nil || f.Close() != nil {
		return ErrCredential
	}
	if err := os.Rename(f.Name(), filepath.Join(s.Dir, credentialName)); err != nil {
		return ErrCredential
	}
	return nil
}

// Forget only detaches RouterForge locally. No native token is revoked, and
// no other application's files or tokens are accessed.
func (s Store) Forget() error {
	if err := s.directory(false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.Remove(filepath.Join(s.Dir, credentialName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrCredential
	}
	return nil
}

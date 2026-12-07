//go:build linux

package universalbackup

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"unicode/utf8"
)

const NativeConfigPath = "keeneticos/running-config.txt"
const NativeStartupConfigPath = "keeneticos/startup-config.txt"

func isNativePath(name string) bool {
	return name == NativeConfigPath || name == NativeStartupConfigPath
}

const MaxNativeConfigBytes = 256 << 10

var ErrNativeConfig = errors.New("BACKUP_KEENETICOS_CONFIG_UNAVAILABLE")

// A read-only CLI text export, not a firmware image or proof that every
// configuration secret is exported by the native CLI.
func validNativeConfig(data []byte) bool {
	if len(data) == 0 || len(data) > MaxNativeConfigBytes || !utf8.Valid(data) || data[len(data)-1] != '\n' {
		return false
	}
	hostname := false
	for _, c := range data {
		if c < 32 && c != '\r' && c != '\n' && c != '\t' || c == 127 {
			return false
		}
	}
	for len(data) > 0 {
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("hostname ")) && len(bytes.TrimSpace(line[len("hostname "):])) > 0 {
			hostname = true
		}
		if (len(line) >= len("error:") && bytes.EqualFold(line[:len("error:")], []byte("error:"))) || (len(line) >= len("Command::Base error") && bytes.EqualFold(line[:len("Command::Base error")], []byte("Command::Base error"))) {
			return false
		}
	}
	return hostname
}

// CaptureRouterEncrypted permits an optional Entware selection plus the
// exact native configuration entry. No plaintext temporary archive is used.
// The producer is internal, bounded and never selected by a user request.
func (s Store) CaptureRouterEncrypted(ctx context.Context, paths []string, key string, read func(context.Context) ([]byte, error), progress Progress) (Result, error) {
	if !ValidKey(key) {
		return Result{}, ErrEncryption
	}
	if read == nil {
		return Result{}, ErrNativeConfig
	}
	return s.capture(ctx, paths, key, read, nil, progress)
}

// CaptureRouterWithStartupEncrypted includes the user-supplied native backup
// as a distinct entry, never as a synthesized running-to-startup conversion.
// A format check does not prove that the file came from the vendor web UI.
func (s Store) CaptureRouterWithStartupEncrypted(ctx context.Context, paths []string, key, source string, read func(context.Context) ([]byte, error), progress Progress) (Result, error) {
	if !ValidKey(key) {
		return Result{}, ErrEncryption
	}
	if filepath.Base(source) != "startup-config.txt" {
		return Result{}, ErrNativeConfig
	}
	if _, err := Normalize(s.Root, []string{source}, s.Dir); err != nil {
		return Result{}, ErrNativeConfig
	}
	startup := func(ctx context.Context) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := s.readMetadata(source, MaxNativeConfigBytes)
		if err != nil || !validNativeConfig(data) {
			clear(data)
			return nil, ErrNativeConfig
		}
		if err = ctx.Err(); err != nil {
			clear(data)
			return nil, err
		}
		return data, nil
	}
	return s.capture(ctx, paths, key, read, startup, progress)
}

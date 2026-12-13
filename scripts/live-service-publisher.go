// Standalone publisher: go run scripts/live-service-publisher.go <init|publish>
// Only the public key and signed feed belong in the repository.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}
type source struct {
	Entries []json.RawMessage `json:"entries"`
}
type feed struct {
	Schema    int               `json:"schema"`
	Revision  uint64            `json:"revision"`
	IssuedAt  time.Time         `json:"issued_at"`
	ExpiresAt time.Time         `json:"expires_at"`
	Entries   []json.RawMessage `json:"entries"`
}

func exclusive(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".live-feed-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: live-service-publisher <init|publish> -key <private key outside repo>")
	}
	action := os.Args[1]
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	keyPath := flags.String("key", "", "developer private key outside repository")
	pubPath := flags.String("public", "components/core/embedded/live-service-public-key.txt", "public key")
	sourcePath := flags.String("source", "live-service/source.json", "publication source")
	outPath := flags.String("out", "live-service/feed.json", "signed output")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if *keyPath == "" {
		return errors.New("-key required")
	}
	if action != "init" && action != "publish" {
		return errors.New("unknown action")
	}
	// Never allow the signing key inside the product checkout.
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(*keyPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, abs)
	if err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))) {
		return errors.New("private key must be outside repository")
	}
	keyBytes, err := os.ReadFile(abs)
	if os.IsNotExist(err) && action == "init" {
		if _, e := os.Stat(*pubPath); !os.IsNotExist(e) {
			return errors.New("public key exists; restore matching private key")
		}
		_, private, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		if e = exclusive(abs, private, 0600); e != nil {
			return e
		}
		keyBytes = private
	} else if err != nil {
		return err
	}
	if len(keyBytes) != ed25519.PrivateKeySize {
		return errors.New("invalid private key file")
	}
	private := ed25519.PrivateKey(keyBytes)
	public := private.Public().(ed25519.PublicKey)
	expected := hex.EncodeToString(public)
	published, err := os.ReadFile(*pubPath)
	if os.IsNotExist(err) && action == "init" {
		if err = exclusive(*pubPath, []byte(expected+"\n"), 0644); err != nil {
			return err
		}
	} else if err != nil || strings.TrimSpace(string(published)) != expected {
		return errors.New("public key does not match local signing key")
	}
	revision := uint64(1)
	previous, err := os.ReadFile(*outPath)
	if err == nil {
		if action == "init" {
			return errors.New("feed already initialized; use publish")
		}
		var e envelope
		var f feed
		if json.Unmarshal(previous, &e) != nil || !ed25519.Verify(public, e.Payload, e.Signature) || json.Unmarshal(e.Payload, &f) != nil || f.Schema != 1 || f.Revision == 0 || f.Revision == ^uint64(0) {
			return errors.New("existing signed feed invalid")
		}
		revision = f.Revision + 1
	} else if !os.IsNotExist(err) || action == "publish" {
		return errors.New("initialize the feed first")
	}
	b, err := os.ReadFile(*sourcePath)
	if err != nil {
		return err
	}
	var s source
	if err = json.Unmarshal(b, &s); err != nil {
		return err
	}
	if s.Entries == nil {
		return errors.New("entries array required")
	}
	now := time.Now().UTC().Truncate(time.Second)
	payload, err := json.Marshal(feed{1, revision, now, now.Add(90 * 24 * time.Hour), s.Entries})
	if err != nil {
		return err
	}
	raw, err := json.Marshal(envelope{payload, ed25519.Sign(private, payload)})
	if err != nil {
		return err
	}
	if len(raw) > 1<<20 {
		return errors.New("feed too large")
	}
	raw = append(raw, '\n')
	if err = atomicWrite(*outPath, raw); err != nil {
		return err
	}
	fmt.Printf("SIGNED FEED REVISION: %d / %d entries\n", revision, len(s.Entries))
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

// Explicit operator-only CLI, never reachable through the Admin HTTP API.
// Recovery keys are provided on stdin, not via argv, environment or logs.
func offlineMigrationCLI(args []string, input io.Reader, output, diagnostic io.Writer) error {
	if len(args) == 0 {
		return errors.New("USAGE: --offline-migration preflight|capture|verify|restore|promote|resume (see UBR-offline-migration.md)")
	}
	action := args[0]
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	source := fs.String("source", "", "detached read-only ext4 mount")
	volume := fs.String("volume", "", "detached writable ext4 mount")
	archive := fs.String("archive", "", "absolute .rfom file")
	expected := fs.String("sha256", "", "verified archive SHA256")
	stage := fs.String("stage", "", "restored wrapper basename")
	promote := fs.Bool("confirm-promotion", false, "explicit promotion to the detached root")
	confirm := fs.Bool("confirm-offline", false, "explicit detached-volume operation")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		return ub.ErrOffline
	}
	if action != "promote" && action != "resume" && (*stage != "" || *promote) {
		return ub.ErrOffline
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch action {
	case "preflight":
		if *source == "" || *volume == "" || *archive != "" || *expected != "" || *confirm {
			return ub.ErrOffline
		}
		result, err := ub.OfflinePreflight(ctx, *source, *volume)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(result)
	case "promote", "resume":
		if !*promote || *confirm || *archive == "" || *volume == "" || *stage == "" || *expected == "" || *source != "" {
			return ub.ErrOffline
		}
	case "capture":
		if !*confirm || *source == "" || *volume == "" || *archive != "" || *expected != "" {
			return ub.ErrOffline
		}
	case "verify":
		if *archive == "" || *source != "" || *volume != "" || *expected != "" || *confirm {
			return ub.ErrOffline
		}
	case "restore":
		if !*confirm || *archive == "" || *volume == "" || *expected == "" || *source != "" {
			return ub.ErrOffline
		}
	default:
		return ub.ErrOffline
	}
	raw, e := io.ReadAll(io.LimitReader(input, 67))
	if e != nil {
		return ub.ErrEncryption
	}
	defer clear(raw)
	key := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if !ub.ValidKey(key) {
		return ub.ErrEncryption
	}
	last := time.Time{}
	progress := func(entries int, bytes int64) {
		if time.Since(last) >= time.Second {
			fmt.Fprintf(diagnostic, "OFFLINE %s entries=%d bytes=%d\n", action, entries, bytes)
			last = time.Now()
		}
	}
	var result ub.OfflineResult
	switch action {
	case "capture":
		result, e = ub.OfflineCapture(ctx, *source, *volume, key, progress)
	case "verify":
		result, e = ub.OfflineVerify(ctx, *archive, key, progress)
	case "restore":
		result, e = ub.OfflineRestore(ctx, *archive, *volume, key, *expected, progress)
	case "promote", "resume":
		result, e = ub.OfflinePromote(ctx, *archive, *volume, *stage, key, *expected, action == "resume", progress)
	}
	if e != nil {
		return e
	}
	return json.NewEncoder(output).Encode(result)
}

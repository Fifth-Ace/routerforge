//go:build linux

package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func rffRecoveryCLI(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return ub.ErrOffline
	}
	action := args[0]
	switch action {
	case "stage", "promote", "resume", "rollback":
	default:
		return ub.ErrOffline
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	archive := flags.String("archive", "", "absolute input .rff")
	volume := flags.String("volume", "", "mounted independent ext4")
	id := flags.String("transaction", "", "chosen 32 hex character transaction ID")
	digest := flags.String("sha256", "", "trusted archive SHA-256")
	confirm := flags.Bool("confirm-offline", false, "confirm writes to the detached recovery volume")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || !*confirm || *archive == "" || *volume == "" || *id == "" || *digest == "" {
		return ub.ErrOffline
	}
	raw, err := io.ReadAll(io.LimitReader(in, 67))
	if err != nil {
		return ub.ErrEncryption
	}
	defer clear(raw)
	key := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if !ub.ValidKey(key) {
		return ub.ErrEncryption
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result, err := ub.RunRFFWorker(ctx, action, *archive, *volume, *id, *digest, key, nil)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

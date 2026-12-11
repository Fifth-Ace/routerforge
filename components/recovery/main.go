//go:build linux

// routerforge-recovery prepares a replacement Entware volume on an independent
// Linux host. It never mounts, formats, activates or starts applications.
package main

import (
	"context"
	"encoding/json"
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

var version = "dev"

func run(args []string, in io.Reader, out, log io.Writer) error {
	if len(args) == 1 && args[0] == "--version" {
		_, err := fmt.Fprintln(out, version)
		return err
	}
	if len(args) == 0 || (args[0] != "prepare" && args[0] != "resume" && args[0] != "inspect") {
		return fmt.Errorf("usage: routerforge-recovery inspect --archive FILE.rff [--sha256 HASH], or prepare|resume with --volume MOUNT --transaction ID --confirm-prepared-volume (key on stdin)")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(log)
	archive := flags.String("archive", "", "absolute RFF archive on independent storage")
	volume := flags.String("volume", "", "mounted detached ext4 volume")
	id := flags.String("transaction", "", "32 lowercase hex characters")
	digest := flags.String("sha256", "", "optional independently recorded SHA256; computed automatically when absent")
	confirm := flags.Bool("confirm-prepared-volume", false, "confirm writes to the detached volume; never activate until PASS")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *archive == "" || (args[0] != "inspect" && (!*confirm || *volume == "" || *id == "")) || (args[0] == "inspect" && (*confirm || *volume != "" || *id != "")) {
		return ub.ErrOffline
	}
	raw, err := io.ReadAll(io.LimitReader(in, 67))
	if err != nil {
		return err
	}
	defer clear(raw)
	key := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if !ub.ValidKey(key) && !(args[0] == "inspect" && key == "") {
		return ub.ErrEncryption
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	last := time.Time{}
	progress := func(entries int, bytes int64) {
		if time.Since(last) >= time.Second {
			fmt.Fprintf(log, "LIVE / ARCHIVE VERIFICATION OR EXTRACTION / entries=%d bytes=%d\n", entries, bytes)
			last = time.Now()
		}
	}
	if args[0] == "inspect" {
		result, err := ub.InspectRFFReplacement(ctx, *archive, *digest, key, progress)
		// A complete read may return a metadata compatibility report and
		// a failure. Emit the report but keep a nonzero exit status.
		if result.Archive.SHA256 != "" {
			if encodeErr := json.NewEncoder(out).Encode(result); encodeErr != nil {
				return encodeErr
			}
		}
		return err
	}
	fmt.Fprintln(log, "PRECHECK / DETACHED VOLUME; NO FORMAT OR ACTIVATION")
	result, err := ub.InstallRFFVolume(ctx, *archive, *volume, *id, *digest, key, args[0] == "resume", progress)
	if err != nil {
		return err
	}
	if result.State != "replacement_prepared" {
		return ub.ErrRestorePlan
	}
	if err = json.NewEncoder(out).Encode(result); err != nil {
		return err
	}
	fmt.Fprintln(log, "RESULT / REPLACEMENT PREPARED AND VERIFIED; OFFLINE ONLY")
	return nil
}
func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

package main

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	"golang.org/x/sys/unix"
)

func main() {
	unix.CloseOnExec(3)
	if name := filepath.Base(os.Args[0]); name == "gzip" || name == "gunzip" {
		if err := decompress(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--self-check" {
		return
	}
	if len(os.Args) != 4 || os.Args[1] != "--current-restore-boot" {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := universalbackup.RunCurrentRestoreBoot(ctx, os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func decompress() error {
	// OPKG passes compressed package members on stdin, not via a path.
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-d", "-c", "-dc", "-cd", "-q", "-f", "-":
		default:
			return fmt.Errorf("unsupported decompression argument")
		}
	}
	src, err := gzip.NewReader(os.Stdin)
	if err != nil {
		return err
	}
	defer src.Close()
	n, err := io.Copy(os.Stdout, io.LimitReader(src, (256<<20)+1))
	if err == nil && n > 256<<20 {
		return fmt.Errorf("package decompression limit")
	}
	return err
}

//go:build !linux

package main

import (
	"errors"
	"io"
	"net/http"
)

func registerUniversalBackupRoutes(mux *http.ServeMux) {}

func offlineMigrationCLI(args []string, input io.Reader, output, diagnostic io.Writer) error {
	return errors.New("offline migration requires Linux")
}

func startUniversalBackupSchedules() {}

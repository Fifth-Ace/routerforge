//go:build !linux

package main

import "net/http"

func registerUniversalBackupRoutes(mux *http.ServeMux) {}

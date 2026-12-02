#!/bin/sh
# Dedicated Linux test and vulnerability gate for the isolated Server Manager.
set -eu
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT/modules/server-manager/runtime"
export GOTOOLCHAIN=go1.26.11 GOWORK=off GOENV=off
export GOFLAGS=-mod=readonly
unset GOOS GOARCH GOMIPS GOARM64 CGO_ENABLED
before="$(sha256sum go.mod go.sum)"
test "$(go env GOVERSION)" = go1.26.11
test "$(go list -m -f '{{.Version}}' golang.org/x/crypto)" = v0.59.0
go mod verify
go test -count=1 -v ./...
CGO_ENABLED=1 go test -race -count=1 ./...
go vet ./...
printf '%s\n' 'W45B_SEC_LINUX_TESTS: PASS'
BIN_DIR="$(mktemp -d "${RUNNER_TEMP:-/tmp}/rf-server-vuln.XXXXXX")"
trap 'rm -rf "$BIN_DIR"' EXIT HUP INT TERM
GOBIN="$BIN_DIR" go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
for arch in arm64 mips mipsle; do
    if [ "$arch" = arm64 ]; then
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOARM64=v8.0 "$BIN_DIR/govulncheck" -db https://vuln.go.dev -show verbose ./...
    else
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOMIPS=softfloat "$BIN_DIR/govulncheck" -db https://vuln.go.dev -show verbose ./...
    fi
    printf 'W45B_SEC_GOVULNCHECK: PASS / %s\n' "$arch"
done
test "$before" = "$(sha256sum go.mod go.sum)"

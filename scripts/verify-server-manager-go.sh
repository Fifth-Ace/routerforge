#!/bin/sh
# Dedicated Linux test and vulnerability gate for the isolated Server Manager.
set -eu
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT/modules/server-manager/runtime"
unset GOROOT
export GOTOOLCHAIN=go1.26.12 GOWORK=off GOENV=off
SDK_ROOT="$(go env GOROOT)"
test -x "$SDK_ROOT/bin/go"
export GOROOT="$SDK_ROOT" PATH="$SDK_ROOT/bin:$PATH" GOTOOLCHAIN=local
printf 'W45B_SEC_SDK: %s\n' "$SDK_ROOT"
test "$(command -v go)" = "$SDK_ROOT/bin/go"
test "$(go env GOVERSION)" = go1.26.12
export GOFLAGS=-mod=readonly
unset GOOS GOARCH GOMIPS GOARM64 CGO_ENABLED
before="$(sha256sum go.mod go.sum)"
test "$(go list -m -f '{{.Version}}' golang.org/x/crypto)" = v0.59.0
test "$(go list -m -f '{{.Version}}' github.com/pkg/sftp)" = v1.13.13
test "$(go list -m -f '{{.Version}}' github.com/kr/fs)" = v0.1.0
go mod download github.com/pkg/sftp github.com/kr/fs
go mod verify
go test -count=1 -v ./...
CGO_ENABLED=1 go test -race -count=1 ./...
go vet ./...
printf '%s\n' 'W45B_SEC_LINUX_TESTS: PASS'
BIN_DIR="$(mktemp -d "${RUNNER_TEMP:-/tmp}/rf-server-vuln.XXXXXX")"
trap 'rm -rf "$BIN_DIR"' EXIT HUP INT TERM
GOBIN="$BIN_DIR" go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
scanner_info="$(go version -m "$BIN_DIR/govulncheck")"
printf '%s\n' "$scanner_info"
printf '%s\n' "$scanner_info" | awk 'NR==1 && $NF=="go1.26.12" {ok=1} END {exit !ok}' || { echo 'SCANNER_TOOLCHAIN_MISMATCH' >&2; exit 1; }
printf '%s\n' "$scanner_info" | awk '$1=="mod" && $2=="golang.org/x/vuln" && $3=="v1.10.0" {ok=1} END {exit !ok}' || { echo 'SCANNER_VERSION_MISMATCH' >&2; exit 1; }
for arch in arm64 mips mipsle; do
    printf 'W45B_SEC_SCAN: GOOS=linux GOARCH=%s SDK=%s\n' "$arch" "$(go env GOVERSION)"
    if [ "$arch" = arm64 ]; then
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOARM64=v8.0 "$BIN_DIR/govulncheck" -db https://vuln.go.dev -show verbose ./...
    else
        CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOMIPS=softfloat "$BIN_DIR/govulncheck" -db https://vuln.go.dev -show verbose ./...
    fi
    printf 'W45B_SEC_GOVULNCHECK: PASS / %s\n' "$arch"
done
test "$before" = "$(sha256sum go.mod go.sum)"

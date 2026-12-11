//go:build linux

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRecoveryCLIRequiresExplicitTargetConfirmation(t *testing.T) {
	var out, log bytes.Buffer
	args := []string{"prepare", "--archive", "/missing.rff", "--volume", "/missing", "--transaction", strings.Repeat("a", 32), "--sha256", strings.Repeat("b", 64)}
	if err := run(args, strings.NewReader(strings.Repeat("c", 64)), &out, &log); err == nil {
		t.Fatal("unconfirmed mutation accepted")
	}
	if err := run([]string{"inspect", "--archive", "/missing.rff", "--sha256", strings.Repeat("b", 64), "--volume", "/missing"}, strings.NewReader(""), &out, &log); err == nil {
		t.Fatal("inspect accepted a target")
	}
}

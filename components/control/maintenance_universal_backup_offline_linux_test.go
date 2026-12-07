//go:build linux

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestOfflineMigrationCLIRejectsUnsafeArguments(t *testing.T) {
	key := strings.Repeat("1", 64)
	for _, args := range [][]string{{}, {"capture", "--source", "/opt", "--volume", "/tmp"}, {"capture", "--source", "/opt", "--volume", "/tmp", "--confirm-offline"}, {"verify", "--archive", "/tmp/none.rfom", "--confirm-offline"}, {"restore", "--archive", "/tmp/none.rfom", "--volume", "/tmp", "--confirm-offline"}, {"verify", "--archive", "/tmp/none.rfom", "--key", key}, {"verify", "--archive", "/tmp/none.rfom"}} {
		var out, diag bytes.Buffer
		e := offlineMigrationCLI(args, strings.NewReader(key+"\n"), &out, &diag)
		if e == nil || out.Len() != 0 || strings.Contains(diag.String(), key) || strings.Contains(e.Error(), key) {
			t.Fatalf("invalid operation accepted or key leaked: %v", len(args))
		}
	}
}

//go:build linux

package main

import (
	"bytes"
	"io"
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

func TestOfflinePromotionRequiresSeparateConfirmation(t *testing.T) {
	for _, action := range []string{"promote", "resume"} {
		args := []string{action, "--archive", "/tmp/file.rfom", "--volume", "/mnt/target", "--stage", "rf-offline-recovery-0123456789abcdef0123456789abcdef", "--sha256", strings.Repeat("0", 64), "--confirm-offline"}
		if err := offlineMigrationCLI(args, strings.NewReader(""), io.Discard, io.Discard); err == nil {
			t.Fatalf("%s accepted capture confirmation", action)
		}
	}
}

//go:build linux

package main

import (
	"errors"
	"fmt"
	"testing"
)

func TestNativeBackupProfileDiagnosticCodes(t *testing.T) {
	for _, stage := range []nativeBackupStageError{nativeSessionError, nativeShareError, nativeDirectoryError, nativeBindingError, nativeListingError, nativeCredentialError} {
		err := fmt.Errorf("private transport detail: %w", stage)
		if !errors.Is(err, errNativeBackup) || nativeBackupProfileError(err) != stage.Error() {
			t.Fatal("diagnostic code lost or generic error classification changed", stage)
		}
	}
	if got := nativeBackupProfileError(errors.New("private transport detail")); got != "BACKUP_STORAGE_PROFILE_UNAVAILABLE" {
		t.Fatal("unexpected public error classification")
	}
}

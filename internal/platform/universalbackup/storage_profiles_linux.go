//go:build linux

package universalbackup

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const storageProfilesFile = "storage-profiles.json"
const MaxStorageProfiles = 16

type SMBEndpoint struct {
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Share            string `json:"share"`
	Directory        string `json:"directory,omitempty"`
	User             string `json:"user"`
	Domain           string `json:"domain,omitempty"`
	SealedCredential []byte `json:"sealed_credential"`
}

type StorageProfile struct {
	SMB          *SMBEndpoint `json:"smb,omitempty"`
	ArchiveCount *int         `json:"archive_count,omitempty"`
	FreeBytes    *uint64      `json:"free_bytes,omitempty"`
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Kind         string       `json:"kind"`
	Binding      string       `json:"binding"`
	Checked      time.Time    `json:"checked"`
}

func ValidStorageProfileName(name string) bool {
	return name != "" && len(name) <= 120 && strings.TrimSpace(name) == name &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

func validateStorageProfiles(rows []StorageProfile) error {
	if len(rows) > MaxStorageProfiles {
		return ErrLimit
	}
	ids, bindings := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		if !scheduleDigest.MatchString(row.ID) || !scheduleDigest.MatchString(row.Binding) ||
			(row.ArchiveCount != nil && (*row.ArchiveCount < 0 || *row.ArchiveCount > 1024)) || ids[row.ID] || bindings[row.Binding] || !ValidStorageProfileName(row.Name) ||
			((row.Kind != "usb" && row.Kind != "smb" && row.Kind != "smb-native") || ((row.Kind == "smb-native") != (row.SMB != nil)) || (row.SMB != nil && (len(row.SMB.SealedCredential) < 29 || len(row.SMB.SealedCredential) > 540))) || row.Checked.IsZero() {
			return ErrStorage
		}
		ids[row.ID], bindings[row.Binding] = true, true
	}
	return nil
}

func (s Store) LoadStorageProfiles() ([]StorageProfile, error) {
	d, err := s.dir(false)
	if os.IsNotExist(err) {
		return []StorageProfile{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer d.Close()
	f, err := privateFile(d, storageProfilesFile)
	if os.IsNotExist(err) {
		return []StorageProfile{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (32<<10)+1))
	if err != nil || len(data) > 32<<10 {
		return nil, ErrStorage
	}
	rows := []StorageProfile{}
	if err := json.Unmarshal(data, &rows); err != nil || rows == nil || validateStorageProfiles(rows) != nil {
		return nil, ErrStorage
	}
	return rows, nil
}

// SaveStorageProfiles must run under the service lock.
func (s Store) SaveStorageProfiles(rows []StorageProfile) error {
	if err := validateStorageProfiles(rows); err != nil {
		return err
	}
	d, err := s.dir(true)
	if err != nil {
		return err
	}
	defer d.Close()
	if f, err := privateFile(d, storageProfilesFile); err == nil {
		f.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(fdPath(d), ".storage-profiles-")
	if err != nil {
		return err
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(rows); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(fdPath(d), storageProfilesFile)); err != nil {
		return err
	}
	return d.Sync()
}

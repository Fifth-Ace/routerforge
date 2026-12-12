//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

type storageProfileRequest struct {
	SMB      *ub.SMBEndpoint `json:"smb,omitempty"`
	Password string          `json:"password,omitempty"`
	Action   string          `json:"action"`
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name,omitempty"`
	MountID  string          `json:"mount_id,omitempty"`
}

type smbConnectionView struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Share     string `json:"share"`
	Directory string `json:"directory"`
	User      string `json:"user"`
	Domain    string `json:"domain"`
}

type storageProfileView struct {
	Connection   *smbConnectionView `json:"connection,omitempty"`
	ArchiveCount *int               `json:"archive_count,omitempty"`
	FreeBytes    *uint64            `json:"free_bytes,omitempty"`
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Kind         string             `json:"kind"`
	Checked      time.Time          `json:"checked"`
}

func storageProfileViews(rows []ub.StorageProfile) []storageProfileView {
	out := make([]storageProfileView, 0, len(rows))
	for _, p := range rows {
		view := storageProfileView{ID: p.ID, Name: p.Name, Kind: p.Kind, Checked: p.Checked, ArchiveCount: p.ArchiveCount, FreeBytes: p.FreeBytes}
		if e := p.SMB; e != nil {
			view.Connection = &smbConnectionView{Host: e.Host, Port: e.Port, Share: e.Share, Directory: e.Directory, User: e.User, Domain: e.Domain}
		}
		out = append(out, view)
	}
	return out
}

func (s *universalBackupService) storageProfiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" {
		writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.store.LoadStorageProfiles()
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "BACKUP_STORAGE_LOCAL_PROFILE_FAILED"})
		return
	}
	writeJSON(w, 200, map[string]any{"profiles": storageProfileViews(rows)})
}

func (s *universalBackupService) changeStorageProfile(w http.ResponseWriter, r *http.Request) {
	var q storageProfileRequest
	invalid := func() { writeJSON(w, 400, map[string]string{"error": "INVALID_REQUEST"}) }
	if r.URL.RawQuery != "" || decodeMutationJSON(w, r, &q) != nil {
		invalid()
		return
	}
	switch q.Action {
	case "create-native", "edit-native":
		if (q.Action == "create-native" && q.ID != "" || q.Action == "edit-native" && !recoveryMountRE.MatchString(q.ID)) || q.MountID != "" || !ub.ValidStorageProfileName(q.Name) || q.SMB == nil ||
			!validSMBEndpoint(*q.SMB) || len(q.SMB.SealedCredential) != 0 || q.Password == "" || len(q.Password) > 512 {
			invalid()
			return
		}
	case "create":
		if q.ID != "" || !ub.ValidStorageProfileName(q.Name) || !recoveryMountRE.MatchString(q.MountID) {
			invalid()
			return
		}
	case "rename", "check", "delete":
		if !recoveryMountRE.MatchString(q.ID) || q.MountID != "" ||
			(q.Action == "rename" && !ub.ValidStorageProfileName(q.Name)) || (q.Action != "rename" && q.Name != "") {
			invalid()
			return
		}
	default:
		invalid()
		return
	}
	if q.Action != "create-native" && q.Action != "edit-native" && (q.SMB != nil || q.Password != "") {
		invalid()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		writeJSON(w, 409, map[string]string{"error": "BACKUP_BUSY"})
		return
	}
	profileError := func(code string) { writeJSON(w, 409, map[string]string{"error": code}) }
	unavailable := func() { profileError("BACKUP_STORAGE_PROFILE_UNAVAILABLE") }
	rows, err := s.store.LoadStorageProfiles()
	if err != nil {
		profileError("BACKUP_STORAGE_LOCAL_PROFILE_FAILED")
		return
	}
	mountID := ""
	checked := -1
	if q.Action == "create-native" || q.Action == "edit-native" {
		creating := q.Action == "create-native"
		if creating && len(rows) >= ub.MaxStorageProfiles {
			unavailable()
			return
		}
		secret := []byte(q.Password)
		defer clear(secret)
		q.Password = ""
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		share, err := openNativeBackup(ctx, *q.SMB, secret, creating)
		if err != nil {
			profileError(nativeBackupProfileError(err))
			return
		}
		defer share.close()
		binding, err := share.binding(ctx, creating)
		if err != nil {
			profileError(nativeBindingError.Error())
			return
		}
		id := q.ID
		index := -1
		for i, profile := range rows {
			if profile.ID == id && profile.SMB != nil && profile.Binding == binding {
				index = i
			} else if profile.Binding == binding {
				profileError("BACKUP_STORAGE_PROFILE_DUPLICATE")
				return
			}
		}
		if creating {
			var entropy [32]byte
			if _, err := rand.Read(entropy[:]); err != nil {
				unavailable()
				return
			}
			id = hex.EncodeToString(entropy[:])
		} else if index < 0 {
			unavailable()
			return
		}

		sealed, err := s.store.SealStorageCredential(id, secret)
		if err != nil {
			profileError(nativeCredentialError.Error())
			return
		}
		q.SMB.SealedCredential = sealed
		profile := ub.StorageProfile{ID: id, Name: q.Name, Kind: "smb-native", Binding: binding, SMB: q.SMB}
		if err := share.checkProfile(ctx, &profile); err != nil {
			profileError(nativeBackupProfileError(err))
			return
		}
		if creating {
			rows = append(rows, profile)
		} else {
			rows[index] = profile
		}

	} else if q.Action == "create" {
		if len(rows) >= ub.MaxStorageProfiles {
			unavailable()
			return
		}
		mounts, err := recoveryReadMounts()
		if err != nil {
			unavailable()
			return
		}
		kind := ""
		for _, m := range mounts {
			if m.ID == q.MountID {
				kind = m.Kind
			}
		}
		if kind == "" {
			unavailable()
			return
		}
		data, err := recoveryStorageCall(r.Context(), "bind-ubr", q.MountID, "", nil)
		binding := strings.TrimSpace(string(data))
		if err != nil || !recoveryMountRE.MatchString(binding) {
			unavailable()
			return
		}
		var id [32]byte
		if _, err := rand.Read(id[:]); err != nil {
			unavailable()
			return
		}
		rows = append(rows, ub.StorageProfile{ID: hex.EncodeToString(id[:]), Name: q.Name, Kind: kind, Binding: binding, Checked: time.Now().UTC()})
		mountID = q.MountID
		checked = len(rows) - 1
	} else {
		idx := -1
		for i, row := range rows {
			if row.ID == q.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			unavailable()
			return
		}
		switch q.Action {
		case "rename":
			rows[idx].Name = q.Name
		case "check":
			if rows[idx].SMB != nil {
				ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
				err := s.withNativeProfile(ctx, rows[idx], func(share *nativeBackupShare) error { return share.checkProfile(ctx, &rows[idx]) })
				cancel()
				if err != nil {
					profileError(nativeBackupProfileError(err))
					return
				}
				rows[idx].Checked = time.Now().UTC()
				break
			}
			data, err := recoveryStorageCall(r.Context(), "resolve-ubr", rows[idx].Binding, "", nil)
			mountID = strings.TrimSpace(string(data))
			if err != nil || !recoveryMountRE.MatchString(mountID) {
				unavailable()
				return
			}
			checked = idx
		case "delete":
			schedules, err := s.store.LoadSchedules()
			if err != nil {
				unavailable()
				return
			}
			for _, rule := range schedules {
				if rule.StorageBinding == rows[idx].Binding {
					writeJSON(w, 409, map[string]string{"error": "BACKUP_STORAGE_PROFILE_IN_USE"})
					return
				}
			}
			rows = append(rows[:idx], rows[idx+1:]...)
		}
	}
	if checked >= 0 {
		data, err := recoveryStorageCall(r.Context(), "probe-ubr", mountID, rows[checked].Binding, nil)
		var probe mountedBackupProbe
		if err != nil || json.Unmarshal(data, &probe) != nil {
			unavailable()
			return
		}
		rows[checked].Checked = time.Now().UTC()
		rows[checked].ArchiveCount = &probe.ArchiveCount
		rows[checked].FreeBytes = probe.FreeBytes
	}
	if err := s.store.SaveStorageProfiles(rows); err != nil {
		profileError("BACKUP_STORAGE_LOCAL_PROFILE_FAILED")
		return
	}
	writeJSON(w, 200, map[string]any{"profiles": storageProfileViews(rows), "mount_id": mountID})
}

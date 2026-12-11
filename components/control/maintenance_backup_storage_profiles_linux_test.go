//go:build linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

func TestBackupStorageProfilesAndSchedule(t *testing.T) {
	s, _, _ := scheduleFixture(t)
	profile := ub.StorageProfile{ID: strings.Repeat("a", 64), Binding: strings.Repeat("b", 64),
		Name: "USB backup", Kind: "usb", Checked: time.Now().UTC()}
	if err := s.store.SaveStorageProfiles([]ub.StorageProfile{profile}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.register(mux)
	call := func(method, suffix string, request any, auth bool) *httptest.ResponseRecorder {
		data, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, universalBackupAPI+suffix, strings.NewReader(string(data)))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), profile.Binding) {
			t.Fatalf("private binding in response: %s", w.Body)
		}
		return w
	}
	edit := storageProfileRequest{Action: "rename", ID: profile.ID, Name: "Archive drive"}
	if w := call("POST", "/storage-profile", edit, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/storage-profile", edit, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call("GET", "/storage-profiles", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), edit.Name) {
		t.Fatal(w.Code, w.Body)
	}
	create := scheduleRequest{Operation: "create", Confirm: "STORE_KEY_AND_SCHEDULE_BACKUP", Name: "Full",
		Full: &ub.FullSchedule{Compression: "fast"}, StorageProfileID: profile.ID, RemoteOnly: true, Hours: 2, Keep: 1}
	if w := call("POST", "/schedule", create, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	rule := scheduleRead(t, s)[0]
	if rule.StorageBinding != profile.Binding || rule.MountID != "" || !rule.RemoteOnly {
		t.Fatalf("schedule stored the wrong target: %+v", rule)
	}
	remove := storageProfileRequest{Action: "delete", ID: profile.ID}
	if w := call("POST", "/storage-profile", remove, true); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call("POST", "/schedule", scheduleRequest{Operation: "delete", Confirm: "DELETE_BACKUP_SCHEDULE", ProfileID: rule.Profile.ID}, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call("POST", "/storage-profile", remove, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
}

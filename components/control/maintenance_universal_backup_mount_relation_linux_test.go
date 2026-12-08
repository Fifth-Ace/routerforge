//go:build linux

package main

import (
	"encoding/json"
	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUBR7AMountRelation(t *testing.T) {
	mounts := recoveryMounts("42 1 8:1 / /tmp/mnt/old rw - ext4 /dev/sda1 rw\n43 1 8:2 / /tmp/mnt/new rw - ext4 /dev/sda2 rw\n44 1 0:7 / /opt/mnt/nas rw - cifs //private/share rw\n")
	if len(mounts) != 3 {
		t.Fatal("fixture")
	}
	classifyUniversalBackupMounts(mounts, "8:1")
	for _, m := range mounts {
		if m.SameFilesystem == nil || *m.SameFilesystem != (m.Point == "/tmp/mnt/old") {
			t.Fatalf("wrong mount relation: %s", m.Point)
		}
	}
	classifyUniversalBackupMounts(mounts, "")
	for _, m := range mounts {
		if m.SameFilesystem != nil {
			t.Fatal("unknown must remain unknown")
		}
	}
	raw, err := json.Marshal(mounts[0])
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err = json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if _, ok := result["same_filesystem"]; ok {
		t.Fatal("unknown serialized as known")
	}
	if _, ok := result["device"]; ok {
		t.Fatal("private device leaked")
	}
}

func TestUBR7AScheduleCreateEnabled(t *testing.T) {
	s, p, key := scheduleFixture(t)
	handler := mutationOnly(func(w http.ResponseWriter, r *http.Request) {
		s.scheduleActionWithLease(w, r, func() (func(), error) { t.Fatal("creation must not execute a job"); return nil, nil })
	})
	call := func(q scheduleRequest, auth bool, code int) {
		t.Helper()
		raw, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", universalBackupAPI+"/schedule", strings.NewReader(string(raw)))
		if auth {
			r.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != code || strings.Contains(w.Body.String(), key) {
			t.Fatalf("unexpected result %d", w.Code)
		}
	}
	create := scheduleRequest{Confirm: "STORE_KEY_AND_SCHEDULE_BACKUP", Operation: "create", ProfileID: p.ID, ProfileDigest: ub.ProfileDigest(p), Key: key, Hours: 24, Keep: 2, EnableNow: true}
	call(create, false, 403)
	before := time.Now().UTC()
	call(create, true, 200)
	after := time.Now().UTC()
	row := scheduleRead(t, s)[0]
	if !row.Enabled || row.State != "scheduled" || row.Next.Before(before.Add(24*time.Hour)) || row.Next.After(after.Add(24*time.Hour)) || len(row.History) != 0 || s.job.ID != "" {
		t.Fatal("not a single scheduled creation")
	}
	bad := scheduleRequest{Confirm: "DISABLE_BACKUP_SCHEDULE", Operation: "disable", ProfileID: p.ID, EnableNow: true}
	call(bad, true, 400)
	call(create, true, 409)
	got := scheduleRead(t, s)[0]
	if !got.Enabled || !got.Next.Equal(row.Next) {
		t.Fatal("rejected request changed rule")
	}
}

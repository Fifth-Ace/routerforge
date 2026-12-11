//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

type cancelSambaSource struct {
	reader *bytes.Reader
	stop   context.CancelFunc
	reads  int
}

func (r *cancelSambaSource) Read(buffer []byte) (int, error) {
	r.reads++
	if r.reads == 2 {
		r.stop()
	}
	return r.reader.Read(buffer)
}

func TestNativeBackupSamba(t *testing.T) {
	if os.Getenv("RF_TEST_SAMBA_LOOPBACK") != "1" {
		t.Skip("requires isolated loopback Samba")
	}
	secret, err := io.ReadAll(io.LimitReader(os.Stdin, 513))
	if err != nil || len(secret) == 0 || len(secret) > 512 {
		t.Fatal("missing Samba fixture credential")
	}
	defer clear(secret)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	service, profile, selectiveKey := scheduleFixture(t)
	endpoint := ub.SMBEndpoint{Host: "127.0.0.1", Port: 14455, Share: "probe", User: "nobody"}
	if os.Getenv("RF_TEST_SAMBA_LOST_REPLY") == "1" {
		endpoint.Port = 14456
	}

	mux := http.NewServeMux()
	service.register(mux)
	call := func(method, suffix string, payload any, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, universalBackupAPI+suffix, bytes.NewReader(body))
		if authorized {
			req.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if bytes.Contains(w.Body.Bytes(), secret) || bytes.Contains(w.Body.Bytes(), []byte("sealed_credential")) {
			t.Fatal("credential was exposed")
		}
		return w
	}
	create := storageProfileRequest{Action: "create-native", Name: "NAS", SMB: &endpoint, Password: string(secret)}
	if got := call(http.MethodPost, "/storage-profile", create, false); got.Code != 403 {
		t.Fatal(got.Code)
	}
	if os.Getenv("RF_TEST_SAMBA_REFUSE") == "1" {
		if got := call(http.MethodPost, "/storage-profile", create, true); got.Code != 409 {
			t.Fatalf("unsafe SMB fixture accepted: %d", got.Code)
		}
		return
	}
	guest := create
	guestEndpoint := endpoint
	guestEndpoint.User = "routerforge-test-nonexistent"
	guest.SMB = &guestEndpoint
	if got := call(http.MethodPost, "/storage-profile", guest, true); got.Code != 409 {
		t.Fatalf("guest fallback accepted: %d", got.Code)
	}

	if got := call(http.MethodPost, "/storage-profile", create, true); got.Code != 200 {
		t.Fatalf("profile creation: %d", got.Code)
	}
	profiles, err := service.store.LoadStorageProfiles()
	if err != nil || len(profiles) != 1 {
		t.Fatalf("profile storage: %v", err)
	}
	p := profiles[0]
	for _, leaf := range []string{"storage-credential.key", "storage-profiles.json"} {
		if _, err := service.store.Capture(ctx, []string{filepath.Join(service.store.Dir, leaf)}, nil); err == nil {
			t.Fatalf("private storage file accepted as selective source: %s", leaf)
		}
	}
	ciphertext := bytes.Clone(p.SMB.SealedCredential)
	ciphertext[len(ciphertext)-1] ^= 0x80
	if _, err := service.store.OpenStorageCredential(p.ID, ciphertext); err == nil {
		t.Fatal("tampered credential decrypted")
	}
	if _, err := service.store.OpenStorageCredential(recoveryHash([]byte("other profile")), p.SMB.SealedCredential); err == nil {
		t.Fatal("credential was reusable under a different profile")
	}

	binding := p.Binding
	unchanged := create
	unchanged.Action = "edit-native"
	unchanged.ID = p.ID
	unchanged.Password = "invalid-test-credential"
	if got := call(http.MethodPost, "/storage-profile", unchanged, true); got.Code != 409 {
		t.Fatalf("incorrect credential accepted: %d", got.Code)
	}
	if got := call(http.MethodPost, "/storage-profile", storageProfileRequest{Action: "check", ID: p.ID}, true); got.Code != 200 {
		t.Fatal(got.Code)
	}
	if os.Getenv("RF_TEST_SAMBA_LIMITED_FILE") == "1" {
		preserved := []byte("prior known-good archive")
		priorDigest := sha256.Sum256(preserved)
		prior := "full-00000000000000000000000000000003.rff"
		if err := service.publishNative(ctx, p, prior, hex.EncodeToString(priorDigest[:]), int64(len(preserved)), bytes.NewReader(preserved)); err != nil {
			t.Fatalf("publish prior fixture: %v", err)
		}
		overflow := bytes.Repeat([]byte{0x42}, 12<<20)
		overflowDigest := sha256.Sum256(overflow)
		larger := "full-00000000000000000000000000000004.rff"
		if err := service.publishNative(ctx, p, larger, hex.EncodeToString(overflowDigest[:]), int64(len(overflow)), bytes.NewReader(overflow)); err == nil {
			t.Fatal("server file limit was ignored")
		}
		err := service.withNativeProfile(ctx, p, func(s *nativeBackupShare) error {
			rows, err := s.archives(ctx)
			if err != nil {
				return err
			}
			if len(rows) != 1 || rows[0].Name != prior {
				t.Fatal("partial publication or prior archive lost")
			}
			return s.verify(ctx, prior, hex.EncodeToString(priorDigest[:]), int64(len(preserved)))
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	encrypted := false
	capture := fullBackupRequest{Confirm: "CAPTURE_LIVE_ENTWARE", Encrypt: &encrypted, Profile: "fast", StorageProfileID: p.ID, RemoteOnly: true}
	if got := call(http.MethodPost, "/full-capture", capture, true); got.Code != 202 && got.Code != 200 {
		t.Fatalf("capture request: %d", got.Code)
	}
	job := scheduleWait(t, service)
	if !job.ExternalCopied || job.State != "full_verified" {
		t.Fatalf("capture did not publish: %+v", job)
	}
	got := call(http.MethodGet, "/external-archives?storage_profile_id="+p.ID, nil, true)
	var archives []ub.Archive
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &archives) != nil || len(archives) != 1 {
		t.Fatalf("list after capture: %d", got.Code)
	}
	archive := archives[0]
	importRequest := fullBackupRequest{Confirm: "IMPORT_FULL_BACKUP", Name: archive.Name, Size: archive.Size, StorageProfileID: p.ID}
	if got := call(http.MethodPost, "/full-import", importRequest, true); got.Code != 202 && got.Code != 200 {
		t.Fatalf("import request: %d", got.Code)
	}
	job = scheduleWait(t, service)
	if job.State != "full_verified" || job.Full == nil {
		t.Fatalf("import did not verify: %+v", job)
	}

	_, preview, err := service.store.FullPreview(ctx, job.Full.Archive.Name, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range preview.Sample {
		if e.Kind != "excluded" && (strings.Contains(e.Path, "storage-credential") || strings.Contains(e.Path, "storage-profiles")) {
			t.Fatal("credential material in plaintext RFF")
		}
	}

	data := []byte("archive fixture")
	digest := sha256.Sum256(data)
	checksum := hex.EncodeToString(digest[:])
	name := "full-1234567890abcdef1234567890abcdef.rff"
	for range 2 {
		if err := service.publishNative(ctx, p, name, checksum, int64(len(data)), bytes.NewReader(data)); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	collision := []byte("changed")
	sum := sha256.Sum256(collision)
	if err := service.publishNative(ctx, p, name, hex.EncodeToString(sum[:]), int64(len(collision)), bytes.NewReader(collision)); err == nil {
		t.Fatal("collision replaced archive")
	}
	err = service.withNativeProfile(ctx, p, func(s *nativeBackupShare) error {
		rows, err := s.archives(ctx)
		if err != nil {
			return err
		}
		if len(rows) != 2 || rows[0].Name != name && rows[1].Name != name {
			t.Fatalf("unexpected rows: %+v", rows)
		}
		if err := s.verify(ctx, name, checksum, int64(len(data))); err != nil {
			return err
		}
		return s.retire(ctx, binding, ub.ScheduledArchive{Name: name, SHA256: checksum, Remote: true})
	})
	if err != nil {
		t.Fatalf("list, verify or retain: %v", err)
	}
	createRule := scheduleRequest{Operation: "create", Confirm: "STORE_KEY_AND_SCHEDULE_BACKUP", Name: "NAS schedule",
		Full: &ub.FullSchedule{Compression: "fast", Encrypted: true}, Key: strings.Repeat("cd", 32),
		StorageProfileID: p.ID, RemoteOnly: true, EnableNow: true, Hours: 2, Keep: 1}
	if got := call(http.MethodPost, "/schedule", createRule, true); got.Code != 200 {
		t.Fatalf("NAS schedule create: %d", got.Code)
	}
	for range 2 {
		rule := scheduleRead(t, service)[0]
		service.scheduleTick(rule.Next, allowScheduleLease)
		if job := scheduleWait(t, service); job.State != "verified" {
			t.Fatalf("NAS schedule did not publish: %+v", job)
		}
	}
	rule := scheduleRead(t, service)[0]
	if len(rule.Archives) != 1 || !rule.Archives[0].Remote {
		t.Fatal("remote retention ledger mismatch")
	}
	got = call(http.MethodGet, "/external-archives?storage_profile_id="+p.ID, nil, true)
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &archives) != nil || len(archives) != 2 {
		t.Fatalf("NAS retention list: %d", got.Code)
	}
	if archives[0].Name != archive.Name && archives[1].Name != archive.Name {
		t.Fatal("retention removed an unrelated archive")
	}

	var encryptedArchive ub.Archive
	for _, row := range archives {
		if row.Name == rule.Archives[0].Name {
			encryptedArchive = row
		}
	}
	if encryptedArchive.Size == 0 {
		t.Fatal("encrypted schedule archive missing")
	}
	importRequest.Name, importRequest.Size, importRequest.Key = encryptedArchive.Name, encryptedArchive.Size, strings.Repeat("ef", 32)
	if got := call(http.MethodPost, "/full-import", importRequest, true); got.Code != 202 && got.Code != 200 {
		t.Fatalf("wrong key import request: %d", got.Code)
	}
	if job := scheduleWait(t, service); job.State != "failed" {
		t.Fatal("wrong recovery key accepted")
	}
	importRequest.Key = createRule.Key
	if got := call(http.MethodPost, "/full-import", importRequest, true); got.Code != 202 && got.Code != 200 {
		t.Fatalf("encrypted import request: %d", got.Code)
	}
	if job := scheduleWait(t, service); job.State != "full_verified" || !job.Full.Format.Encrypted {
		t.Fatal("encrypted RFF did not verify")
	}
	cancelCtx, stop := context.WithCancel(ctx)
	stop()
	if err := service.publishNative(cancelCtx, p, name, checksum, int64(len(data)), bytes.NewReader(data)); err == nil {
		t.Fatal("cancelled publish succeeded")
	}
	const cancelled = "full-00000000000000000000000000000002.rff"
	large := bytes.Repeat([]byte{0x42}, 192<<10)
	largeDigest := sha256.Sum256(large)
	active, finish := context.WithCancel(ctx)
	src := &cancelSambaSource{reader: bytes.NewReader(large), stop: finish}
	err = service.publishNative(active, p, cancelled, hex.EncodeToString(largeDigest[:]), int64(len(large)), src)
	finish()
	if err == nil || src.reads < 2 {
		t.Fatal("active SMB cancellation was not exercised")
	}
	err = service.withNativeProfile(ctx, p, func(s *nativeBackupShare) error {
		rows, err := s.archives(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Name == cancelled {
				t.Fatal("cancelled archive became visible")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	unreachable := *p.SMB
	unreachable.Port = 1
	pUnavailable := p
	pUnavailable.SMB = &unreachable
	if err := service.publishNative(ctx, pUnavailable, name, checksum, int64(len(data)), bytes.NewReader(data)); err == nil {
		t.Fatal("unavailable server reported success")
	}

	for _, encrypt := range []bool{false, true} {
		var captured ub.Result
		var err error
		key, confirm := "", "EXPORT_PLAINTEXT_BACKUP"
		if encrypt {
			key, confirm = selectiveKey, "EXPORT_ENCRYPTED_BACKUP"
			captured, err = service.store.CaptureEncrypted(ctx, profile.Paths, key, nil)
		} else {
			captured, err = service.store.Capture(ctx, profile.Paths, nil)
		}
		if err != nil {
			t.Fatalf("selective fixture capture: %v", err)
		}
		req := universalBackupRequest{Confirm: confirm, Name: captured.Archive.Name, Key: key, StorageProfileID: p.ID}
		if got := call(http.MethodPost, "/export", req, true); got.Code != 202 && got.Code != 200 {
			t.Fatalf("selective export request: %d", got.Code)
		}
		if job := scheduleWait(t, service); job.State != "verified" {
			t.Fatalf("selective export failed: %s", job.Error)
		}
		if err := service.store.Delete(captured.Archive.Name); err != nil {
			t.Fatal(err)
		}
		req.Confirm = "IMPORT_BACKUP"
		if got := call(http.MethodPost, "/import", req, true); got.Code != 202 && got.Code != 200 {
			t.Fatalf("selective import request: %d", got.Code)
		}
		if job := scheduleWait(t, service); job.State != "verified" || job.Result == nil {
			t.Fatalf("selective import failed: %s", job.Error)
		}
	}
	if err := service.publishNative(ctx, p, name, checksum, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	importRequest.Name, importRequest.Size, importRequest.Key = name, int64(len(data)), ""
	if got := call(http.MethodPost, "/full-import", importRequest, true); got.Code != 202 && got.Code != 200 {
		t.Fatalf("corrupt RFF import request: %d", got.Code)
	}
	if job := scheduleWait(t, service); job.State != "failed" {
		t.Fatal("corrupt RFF accepted")
	}

	if os.Getenv("RF_TEST_SAMBA_LOST_REPLY") == "1" {
		const ambiguous = "full-00000000000000000000000000000001.rff"
		if err := service.publishNative(ctx, p, ambiguous, checksum, int64(len(data)), bytes.NewReader(data)); err == nil {
			t.Fatal("lost rename response reported success before read-back")
		}
		if err := service.withNativeProfile(ctx, p, func(s *nativeBackupShare) error { return s.verify(ctx, ambiguous, checksum, int64(len(data))) }); err != nil {
			t.Fatalf("server never completed rename: %v", err)
		}
		if err := service.publishNative(ctx, p, ambiguous, checksum, int64(len(data)), bytes.NewReader(data)); err != nil {
			t.Fatalf("idempotent retry did not confirm the prior publication: %v", err)
		}
	}

	for _, encrypt := range []bool{false, true} {
		capture := universalBackupRequest{Confirm: "BACKUP_PLAINTEXT_LOCAL", Paths: profile.Paths, StorageProfileID: p.ID}
		if encrypt {
			capture.Confirm, capture.Key = "BACKUP_ENCRYPTED_LOCAL", selectiveKey
		}
		if got := call(http.MethodPost, "/capture", capture, true); got.Code != 202 {
			t.Fatalf("direct selective capture: %d", got.Code)
		}
		job := scheduleWait(t, service)
		if job.State != "verified" || !job.ExternalCopied || job.Result == nil {
			t.Fatalf("direct selective publication: %+v", job)
		}
		created := job.Result
		if err := service.withNativeProfile(ctx, p, func(share *nativeBackupShare) error {
			return share.verify(ctx, created.Archive.Name, created.SHA256, created.Archive.Size)
		}); err != nil {
			t.Fatal(err)
		}
	}
	unknown := universalBackupRequest{Confirm: "BACKUP_PLAINTEXT_LOCAL", Paths: profile.Paths, StorageProfileID: recoveryHash([]byte("missing profile"))}
	if got := call(http.MethodPost, "/capture", unknown, true); got.Code != 202 {
		t.Fatalf("selective failure fixture: %d", got.Code)
	}
	job = scheduleWait(t, service)
	if job.State != "failed" || job.ExternalCopied || job.Result == nil {
		t.Fatalf("local capture was lost or publication was misreported: %+v", job)
	}
	if _, err := service.store.VerifyKey(ctx, job.Result.Archive.Name, ""); err != nil {
		t.Fatal(err)
	}

	// Simulate process loss at each remote phase with the same durable
	// pre-retirement ledger the real scheduler writes before renaming.
	for i, deleted := range []bool{false, true} {
		old := ub.ScheduledArchive{Name: []string{
			"full-00000000000000000000000000000005.rff",
			"full-00000000000000000000000000000006.rff",
		}[i], SHA256: checksum, Remote: true}
		if err := service.publishNative(ctx, p, old.Name, checksum, int64(len(data)), bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		running := rule
		running.State, running.Enabled = "running", true
		running.Archives = []ub.ScheduledArchive{old, rule.Archives[0]}
		if err := service.store.SaveSchedules([]ub.Schedule{running}); err != nil {
			t.Fatal(err)
		}
		var claimed string
		if err := service.withNativeProfile(ctx, p, func(share *nativeBackupShare) error {
			var err error
			claimed, err = share.claimRetirement(ctx, binding, old)
			if err == nil && deleted {
				err = share.finishRetirement(ctx, binding, old, claimed)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		restarted := &universalBackupService{store: service.store}
		restarted.scheduleTick(running.Next, func() (func(), error) {
			t.Fatal("interrupted schedule attempted another backup")
			return nil, nil
		})
		interrupted := scheduleRead(t, restarted)[0]
		if interrupted.State != "interrupted" || interrupted.Enabled || len(interrupted.Archives) != 2 {
			t.Fatalf("interrupted ledger misreported: %+v", interrupted)
		}
		if err := restarted.withNativeProfile(ctx, p, func(share *nativeBackupShare) error {
			if _, err := share.Lstat(ctx, share.path(old.Name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("original still present or uncertain: %v", err)
			}
			if deleted {
				if _, err := share.Lstat(ctx, share.path(claimed)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("removed claim still present or uncertain: %v", err)
				}
			} else if err := share.verify(ctx, claimed, checksum, int64(len(data))); err != nil {
				return err
			}
			if err := share.verify(ctx, name, checksum, int64(len(data))); err != nil {
				return err
			}
			return share.verify(ctx, rule.Archives[0].Name, rule.Archives[0].SHA256, 0)
		}); err != nil {
			t.Fatal(err)
		}
	}

	p.Binding = recoveryHash([]byte("substituted"))
	if err := service.publishNative(ctx, p, name, checksum, int64(len(data)), bytes.NewReader(data)); err == nil {
		t.Fatal("substituted binding accepted")
	}
}

// The two sizes deliberately differ: FragmentSize is sectors per allocation unit.
type nativeCapacityFixture struct {
	block, fragment, available uint64
}

func (f nativeCapacityFixture) BlockSize() uint64           { return f.block }
func (f nativeCapacityFixture) FragmentSize() uint64        { return f.fragment }
func (f nativeCapacityFixture) TotalBlockCount() uint64     { return ^uint64(0) }
func (f nativeCapacityFixture) FreeBlockCount() uint64      { return ^uint64(0) }
func (f nativeCapacityFixture) AvailableBlockCount() uint64 { return f.available }

func TestNativeBackupAvailableBytes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		info    nativeCapacityFixture
		want    uint64
		invalid bool
	}{
		{"512-byte sectors", nativeCapacityFixture{4096, 8, 257215693}, 1053555478528, false},
		{"4096-byte sectors", nativeCapacityFixture{16384, 4, 100000}, 1638400000, false},
		{"full volume", nativeCapacityFixture{4096, 8, 0}, 0, false},
		{"invalid block size", nativeCapacityFixture{0, 0, 5}, 0, true},
		{"overflow", nativeCapacityFixture{4096, 8, ^uint64(0)}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := nativeBackupAvailableBytes(tc.info)
			if tc.invalid {
				if got != nil {
					t.Fatal("invalid capacity reported")
				}
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("capacity = %v, want %d bytes", got, tc.want)
			}
		})
	}
}

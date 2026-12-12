//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
	smb "github.com/hirochachacha/go-smb2/v2"
	"github.com/hirochachacha/go-smb2/v2/auth"
	"github.com/hirochachacha/go-smb2/v2/x/wire"
)

var smbHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
var smbSegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9 _.-]{0,63}$`)
var errNativeBackup = errors.New("BACKUP_NATIVE_SMB_UNAVAILABLE_OR_UNSAFE")

// Only fixed diagnostic codes cross the API boundary. Do not expose server
// responses, usernames, addresses or credentials from transport errors.
type nativeBackupStageError string

func (e nativeBackupStageError) Error() string { return string(e) }
func (e nativeBackupStageError) Unwrap() error { return errNativeBackup }

const (
	nativeSessionError    nativeBackupStageError = "BACKUP_SMB_SESSION_FAILED"
	nativeShareError      nativeBackupStageError = "BACKUP_SMB_SHARE_FAILED"
	nativeDirectoryError  nativeBackupStageError = "BACKUP_SMB_DIRECTORY_FAILED"
	nativeBindingError    nativeBackupStageError = "BACKUP_SMB_BINDING_FAILED"
	nativeListingError    nativeBackupStageError = "BACKUP_SMB_LIST_FAILED"
	nativeCredentialError nativeBackupStageError = "BACKUP_STORAGE_LOCAL_CREDENTIAL_FAILED"
)

func nativeBackupProfileError(err error) string {
	var stage nativeBackupStageError
	if errors.As(err, &stage) {
		return stage.Error()
	}
	return "BACKUP_STORAGE_PROFILE_UNAVAILABLE"
}

type nativeBackupShare struct {
	*smb.Share
	session *smb.Session
	dir     string
}

func validSMBEndpoint(e ub.SMBEndpoint) bool {
	if (!smbHost.MatchString(e.Host) && net.ParseIP(e.Host) == nil) || e.Port < 1 || e.Port > 65535 ||
		!smbSegment.MatchString(e.Share) || strings.TrimRight(e.Share, ". ") != e.Share ||
		e.User == "" || len(e.User) > 128 || len(e.Domain) > 128 || strings.ContainsAny(e.User+e.Domain, "\x00\r\n") || len(e.Directory) > 240 {
		return false
	}
	if e.Directory != "" {
		for _, name := range strings.Split(e.Directory, "/") {
			if !smbSegment.MatchString(name) || strings.TrimRight(name, ". ") != name {
				return false
			}
		}
	}
	return true
}

func openNativeBackup(ctx context.Context, e ub.SMBEndpoint, secret []byte, create bool) (*nativeBackupShare, error) {
	if !validSMBEndpoint(e) || len(secret) == 0 || len(secret) > 512 {
		return nil, errNativeBackup
	}
	timed, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dialer := smb.Dialer{Credentials: auth.NTLMCredential{User: e.User, Domain: e.Domain, Password: string(secret)},
		RequireMessageSigning: true, TransportDialer: smb.TCPDialer{Port: e.Port}, IOPipelineDepth: 1}
	session, err := dialer.Dial(timed, e.Host)
	if err != nil {
		return nil, nativeSessionError
	}
	share, err := session.Mount(timed, e.Share)
	if err != nil {
		session.Close()
		return nil, nativeShareError
	}
	s := &nativeBackupShare{Share: share, session: session}
	if e.Directory != "" {
		for _, name := range strings.Split(e.Directory, "/") {
			path := s.path(name)
			info, err := s.Lstat(timed, path)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				s.close()
				return nil, nativeDirectoryError
			}
			s.dir = path
		}
	}
	path := s.path("routerforge-universal-backup")
	if create {
		if err := share.Mkdir(timed, path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			s.close()
			return nil, nativeDirectoryError
		}
	}
	info, err := share.Lstat(timed, path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		s.close()
		return nil, nativeDirectoryError
	}
	s.dir = path
	return s, nil
}

func (s *nativeBackupShare) close() { s.session.Close() }

func (s *nativeBackupShare) path(name string) string {
	if s.dir == "" {
		return name
	}
	return s.dir + "\\" + name
}

func (s *nativeBackupShare) binding(ctx context.Context, create bool) (string, error) {
	path := s.path(backupMountMarker)
	if create {
		var entropy [32]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return "", errNativeBackup
		}
		f, err := s.OpenFile(ctx, path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, err = f.Write(ctx, []byte(hex.EncodeToString(entropy[:])))
			if err == nil {
				err = f.Sync(ctx)
			}
			closed := f.Close(ctx)
			if err != nil || closed != nil {
				return "", errNativeBackup
			}
		} else if !errors.Is(err, os.ErrExist) {
			return "", errNativeBackup
		}
	}
	var marker string
	err := s.read(ctx, backupMountMarker, func(reader io.Reader, size int64) error {
		if size != 64 {
			return errNativeBackup
		}
		data, err := io.ReadAll(reader)
		if err != nil || !recoveryMountRE.Match(data) {
			return errNativeBackup
		}
		marker = recoveryHash(data)
		return nil
	})
	return marker, err
}

func (s *nativeBackupShare) rename(ctx context.Context, from, to string) error {
	reply, err := s.Request().WithFollowSymlinks(false).
		Create(s.path(from), wire.DELETE, wire.FILE_OPEN, wire.FILE_NON_DIRECTORY_FILE|wire.FILE_OPEN_REPARSE_POINT, 0).
		SetInfo(wire.SMB2_0_INFO_FILE, wire.FileRenameInformation, 0,
			&wire.FileRenameInformationType2Encoder{ReplaceIfExists: 0, FileName: s.path(to)}).
		Close().Do(ctx)
	if err == nil {
		reply.Close()
	}
	return err
}

func (s *nativeBackupShare) read(ctx context.Context, name string, consume func(io.Reader, int64) error) error {
	path := s.path(name)
	info, err := s.Lstat(ctx, path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > ub.MaxArchiveBytes {
		return errNativeBackup
	}
	f, err := s.Open(ctx, path)
	if err != nil {
		return errNativeBackup
	}
	defer f.Close(ctx)
	after, err := f.Stat(ctx)
	if err != nil || !smb.SameFile(info, after) || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return errNativeBackup
	}
	return consume(io.LimitReader(f.WithContext(ctx), info.Size()+1), info.Size())
}

func (s *nativeBackupShare) verify(ctx context.Context, name, digest string, size int64) error {
	return s.read(ctx, name, func(src io.Reader, observed int64) error {
		hash := sha256.New()
		n, err := io.CopyBuffer(hash, src, make([]byte, 64<<10))
		if err != nil || n != observed || (size > 0 && n != size) || hex.EncodeToString(hash.Sum(nil)) != digest {
			return errNativeBackup
		}
		return nil
	})
}

func (s *nativeBackupShare) publish(ctx context.Context, name, digest, binding string, size int64, source io.Reader) error {
	if !externalExportName(name) || !recoveryMountRE.MatchString(digest) || size <= 0 || size > ub.MaxArchiveBytes {
		return errNativeBackup
	}
	current, err := s.binding(ctx, false)
	if err != nil || current != binding {
		return errNativeBackup
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return errNativeBackup
	}
	tmp := ".ubr-partial-" + hex.EncodeToString(id[:])
	f, err := s.OpenFile(ctx, s.path(tmp), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errNativeBackup
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = s.Remove(cleanup, s.path(tmp))
	}()
	hash := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(f.WithContext(ctx), hash), io.LimitReader(source, size+1), make([]byte, 64<<10))
	if err == nil {
		err = f.Sync(ctx)
	}
	closed := f.Close(ctx)
	if err != nil || closed != nil || n != size || hex.EncodeToString(hash.Sum(nil)) != digest {
		return errNativeBackup
	}
	if err := s.verify(ctx, tmp, digest, size); err != nil {
		return err
	}
	current, err = s.binding(ctx, false)
	if err != nil || current != binding {
		return errNativeBackup
	}
	// A lost response or replay is successful only when the named object matches.
	_ = s.rename(ctx, tmp, name)
	return s.verify(ctx, name, digest, size)
}

func (s *universalBackupService) withNativeProfile(ctx context.Context, p ub.StorageProfile, work func(*nativeBackupShare) error) error {
	if p.SMB == nil {
		return errNativeBackup
	}
	secret, err := s.store.OpenStorageCredential(p.ID, p.SMB.SealedCredential)
	if err != nil {
		return nativeCredentialError
	}
	defer clear(secret)
	share, err := openNativeBackup(ctx, *p.SMB, secret, false)
	if err != nil {
		return err
	}
	defer share.close()
	marker, err := share.binding(ctx, false)
	if err != nil || marker != p.Binding {
		return nativeBindingError
	}
	return work(share)
}

func (s *universalBackupService) nativeProfile(id string, matchBinding bool) (ub.StorageProfile, error) {
	rows, err := s.store.LoadStorageProfiles()
	if err != nil {
		return ub.StorageProfile{}, err
	}
	for _, p := range rows {
		if p.SMB != nil && ((!matchBinding && p.ID == id) || (matchBinding && p.Binding == id)) {
			return p, nil
		}
	}
	return ub.StorageProfile{}, os.ErrNotExist
}

func (s *universalBackupService) publishNative(ctx context.Context, p ub.StorageProfile, name, digest string, size int64, source io.Reader) error {
	return s.withNativeProfile(ctx, p, func(share *nativeBackupShare) error {
		return share.publish(ctx, name, digest, p.Binding, size, source)
	})
}

type nativeBoundReader struct {
	source io.Reader
	check  func() error
}

func (r *nativeBoundReader) Read(buffer []byte) (int, error) {
	n, err := r.source.Read(buffer)
	if err == io.EOF {
		if checkErr := r.check(); checkErr != nil {
			return n, checkErr
		}
	}
	return n, err
}

func (s *nativeBackupShare) archives(ctx context.Context) ([]ub.Archive, error) {
	f, err := s.Open(ctx, s.dir)
	if err != nil {
		return nil, errNativeBackup
	}
	defer f.Close(ctx)
	entries, err := f.Readdir(ctx, 1025)
	if (err != nil && err != io.EOF) || len(entries) > 1024 {
		return nil, errNativeBackup
	}
	rows := make([]ub.Archive, 0)
	for _, e := range entries {
		if externalExportName(e.Name()) && e.Mode().IsRegular() && e.Size() > 0 && e.Size() <= ub.MaxArchiveBytes {
			rows = append(rows, ub.Archive{Name: e.Name(), Size: e.Size(), Created: e.ModTime()})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows, nil
}

// Claim names carry the managed archive name and a random suffix. An
// operator can match a stranded claim to the ledger without reusing its path.
func (s *nativeBackupShare) claimRetirement(ctx context.Context, binding string, old ub.ScheduledArchive) (string, error) {
	if !old.Remote || !externalExportName(old.Name) || !recoveryMountRE.MatchString(old.SHA256) {
		return "", errNativeBackup
	}
	if err := s.verify(ctx, old.Name, old.SHA256, 0); err != nil {
		return "", err
	}
	marker, err := s.binding(ctx, false)
	if err != nil || marker != binding {
		return "", errNativeBackup
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", errNativeBackup
	}
	claimed := ".ubr-retire-" + old.Name + "-" + hex.EncodeToString(id[:])
	if err := s.rename(ctx, old.Name, claimed); err != nil {
		return "", errNativeBackup
	}
	return claimed, nil
}

func (s *nativeBackupShare) finishRetirement(ctx context.Context, binding string, old ub.ScheduledArchive, claimed string) error {
	marker, err := s.binding(ctx, false)
	if err != nil || marker != binding {
		return errNativeBackup
	}
	if err := s.verify(ctx, claimed, old.SHA256, 0); err != nil {
		return err
	}
	if err := s.Remove(ctx, s.path(claimed)); err != nil {
		return errNativeBackup
	}
	return nil
}

func (s *nativeBackupShare) retire(ctx context.Context, binding string, old ub.ScheduledArchive) error {
	claimed, err := s.claimRetirement(ctx, binding, old)
	if err != nil {
		return err
	}
	return s.finishRetirement(ctx, binding, old, claimed)
}

func (s *nativeBackupShare) checkProfile(ctx context.Context, p *ub.StorageProfile) error {
	rows, err := s.archives(ctx)
	if err != nil {
		return nativeListingError
	}
	count := len(rows)
	p.ArchiveCount = &count
	p.FreeBytes = nil
	if stats, err := s.Statfs(ctx, s.dir); err == nil {
		p.FreeBytes = nativeBackupAvailableBytes(stats)
	}
	p.Checked = time.Now().UTC()
	return nil
}

// AvailableBlockCount reports allocation units available to the authenticated user.
// The SMB fragment size is a sector count, not the byte size of an allocation unit.
func nativeBackupAvailableBytes(stats smb.FileFsInfo) *uint64 {
	size := stats.BlockSize()
	blocks := stats.AvailableBlockCount()
	if size == 0 || blocks > ^uint64(0)/size {
		return nil
	}
	free := size * blocks
	return &free
}

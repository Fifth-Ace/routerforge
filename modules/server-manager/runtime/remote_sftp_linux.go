package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// A separate authenticated SFTP subsystem, never a local shell or command.
// All transfers are bounded and streaming. No files are staged on the router.
const sftpMaxFile = int64(32 << 20)
const sftpMaxEdit = int64(256 << 10)
const sftpMaxEntries = 2048
const sftpChunk = 32 << 10

var errSFTPProtocol = errors.New("SFTP_PROTOCOL_INVALID")

type sftpRequest struct {
	ID       uint32 `json:"id"`
	Op       string `json:"op"`
	Path     string `json:"path"`
	Dest     string `json:"dest,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Revision string `json:"revision,omitempty"`
}
type sftpEntry struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Mode     string `json:"mode"`
	Modified string `json:"modified"`
}
type sftpResponse struct {
	ID       uint32     `json:"id"`
	Type     string     `json:"type"`
	Error    string     `json:"error,omitempty"`
	Path     string     `json:"path,omitempty"`
	Size     int64      `json:"size,omitempty"`
	Bytes    int64      `json:"bytes,omitempty"`
	Revision string     `json:"revision,omitempty"`
	Entry    *sftpEntry `json:"entry,omitempty"`
}

func sftpMessage(w *terminalWriter, m sftpResponse) error {
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	return w.frame(1, b)
}
func sftpPath(p string) bool {
	return len(p) > 0 && len(p) <= 4096 && utf8.ValidString(p) && strings.HasPrefix(p, "/") && path.Clean(p) == p && strings.IndexFunc(p, unicode.IsControl) < 0
}
func sftpName(p string) bool {
	return p != "" && p != "." && p != ".." && len(p) <= 1024 && utf8.ValidString(p) && !strings.Contains(p, "/") && strings.IndexFunc(p, unicode.IsControl) < 0
}
func sftpMode(s string) (os.FileMode, bool) {
	if len(s) != 3 {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, false
		}
	}
	n, e := strconv.ParseUint(s, 8, 12)
	return os.FileMode(n), e == nil
}
func sftpValidRequest(a sftpRequest) bool {
	if a.ID == 0 || (a.Path == "" && a.Op != "list") || (a.Path != "" && !sftpPath(a.Path)) {
		return false
	}
	if a.Op != "list" && a.Path == "/" {
		return false
	}
	if a.Dest != "" && (!sftpPath(a.Dest) || a.Dest == "/") {
		return false
	}
	if a.Op != "rename" && a.Op != "copy" && a.Dest != "" || a.Op != "chmod" && a.Mode != "" || a.Op != "edit" && a.Revision != "" {
		return false
	}
	if a.Op != "upload" && a.Op != "edit" && a.Size != 0 {
		return false
	}
	switch a.Op {
	case "list", "download", "read", "mkdir", "touch", "remove", "hash":
		return true
	case "rename", "copy":
		return a.Dest != "" && a.Dest != a.Path && !strings.HasPrefix(a.Dest, a.Path+"/")
	case "chmod":
		_, ok := sftpMode(a.Mode)
		return ok
	case "upload":
		return a.Size >= 0 && a.Size <= sftpMaxFile
	case "edit":
		_, e := hex.DecodeString(a.Revision)
		return len(a.Revision) == 64 && e == nil && a.Size >= 0 && a.Size <= sftpMaxEdit
	}
	return false
}
func sftpKind(fi os.FileInfo) string {
	if fi.Mode()&os.ModeSymlink != 0 {
		return "link"
	}
	if fi.IsDir() {
		return "directory"
	}
	if fi.Mode().IsRegular() {
		return "file"
	}
	return "special"
}
func sftpError(e error) string {
	switch {
	case errors.Is(e, os.ErrNotExist):
		return "SFTP_NOT_FOUND"
	case errors.Is(e, os.ErrPermission):
		return "SFTP_PERMISSION_DENIED"
	case errors.Is(e, os.ErrExist):
		return "SFTP_EXISTS"
	}
	return "SFTP_OPERATION_FAILED"
}
func sftpRegular(c *sftp.Client, p string, limit int64) (os.FileInfo, string) {
	fi, e := c.Lstat(p)
	if e != nil {
		return nil, sftpError(e)
	}
	if !fi.Mode().IsRegular() {
		return nil, "SFTP_REGULAR_FILE_REQUIRED"
	}
	if fi.Size() < 0 || fi.Size() > limit {
		return nil, "SFTP_FILE_TOO_LARGE"
	}
	return fi, ""
}
func sftpDigest(c *sftp.Client, p string) (string, error) {
	fi, code := sftpRegular(c, p, sftpMaxEdit)
	if code != "" {
		return "", errSFTPProtocol
	}
	f, e := c.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, sftpMaxEdit+1))
	if e != nil || n != fi.Size() {
		return "", errSFTPProtocol
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func sftpAbsent(c *sftp.Client, p string) string {
	_, e := c.Lstat(p)
	if e == nil {
		return "SFTP_EXISTS"
	}
	if !errors.Is(e, os.ErrNotExist) {
		return sftpError(e)
	}
	return ""
}

// An upload must be explicitly initiated and then stream exactly the declared
// length. Ping/pong can interleave; unexpected commands close the session.
func sftpDataFrame(r io.Reader, w *terminalWriter) ([]byte, error) {
	for {
		op, b, e := readTerminalFrame(r)
		if e != nil {
			return nil, e
		}
		switch op {
		case 2:
			if len(b) == 0 || len(b) > sftpChunk {
				return nil, errSFTPProtocol
			}
			return b, nil
		case 9:
			if e = w.frame(10, b); e != nil {
				return nil, e
			}
		case 10:
		default:
			return nil, errSFTPProtocol
		}
	}
}

// Use a sibling temporary file and publish only after a complete transfer.
// On disconnect the normal cleanup is best-effort; hard kill can leave a
// .routerforge-upload-* file on the remote host, never on the router.
// Save prior bytes in a private, exclusive sibling before publishing an edit.
// Closing and reading the backup verifies its contents; SFTP cannot promise
// filesystem-wide CAS or durability across remote power loss.
func sftpEditBackup(c *sftp.Client, source, backup, revision string, old os.FileInfo) string {
	if !sftpPath(backup) {
		return "SFTP_BACKUP_FAILED"
	}
	in, e := c.Open(source)
	if e != nil {
		return "SFTP_BACKUP_FAILED"
	}
	defer in.Close()
	out, e := c.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if e != nil {
		return "SFTP_BACKUP_FAILED"
	}
	keep := false
	defer func() {
		_ = out.Close()
		if !keep {
			_ = c.Remove(backup)
		}
	}()
	if e = out.Chmod(0600); e != nil {
		return "SFTP_BACKUP_FAILED"
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, sftpMaxEdit+1))
	if e != nil || n != old.Size() || hex.EncodeToString(h.Sum(nil)) != revision {
		return "SFTP_EDIT_CONFLICT"
	}
	if e = out.Close(); e != nil {
		return "SFTP_BACKUP_FAILED"
	}
	fi, code := sftpRegular(c, backup, sftpMaxEdit)
	if code != "" || fi.Mode().Perm() != 0600 || fi.Size() != old.Size() {
		return "SFTP_BACKUP_FAILED"
	}
	got, e := sftpDigest(c, backup)
	if e != nil || got != revision {
		return "SFTP_BACKUP_FAILED"
	}
	keep = true
	return ""
}

func sftpUpload(c *sftp.Client, r io.Reader, w *terminalWriter, a sftpRequest) (string, error) {
	edit := a.Op == "edit"
	var old os.FileInfo
	if edit {
		var code string
		old, code = sftpRegular(c, a.Path, sftpMaxEdit)
		if code != "" {
			return code, nil
		}
		if _, ok := c.HasExtension("posix-rename@openssh.com"); !ok {
			return "SFTP_ATOMIC_RENAME_UNSUPPORTED", nil
		}
		got, e := sftpDigest(c, a.Path)
		if e != nil || got != a.Revision {
			return "SFTP_EDIT_CONFLICT", nil
		}
	} else if code := sftpAbsent(c, a.Path); code != "" {
		return code, nil
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return "SFTP_OPERATION_FAILED", nil
	}
	temp := path.Join(path.Dir(a.Path), ".routerforge-upload-"+hex.EncodeToString(nonce[:]))
	f, e := c.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if e != nil {
		return sftpError(e), nil
	}
	published := false
	defer func() {
		_ = f.Close()
		if !published {
			_ = c.Remove(temp)
		}
	}()
	if e = f.Chmod(0600); e != nil {
		return sftpError(e), nil
	}
	if e = sftpMessage(w, sftpResponse{ID: a.ID, Type: "ready", Size: a.Size}); e != nil {
		return "", e
	}
	var written int64
	newDigest := sha256.New()
	for written < a.Size {
		b, e := sftpDataFrame(r, w)
		if e != nil {
			return "", e
		}
		if int64(len(b)) > a.Size-written {
			return "", errSFTPProtocol
		}
		n, e := f.Write(b)
		if edit {
			_, _ = newDigest.Write(b)
		}
		clear(b)
		if e != nil || n != len(b) {
			return "SFTP_WRITE_FAILED", nil
		}
		written += int64(n)
		if e = sftpMessage(w, sftpResponse{ID: a.ID, Type: "progress", Bytes: written, Size: a.Size}); e != nil {
			return "", e
		}
	}
	if edit {
		// Preserve owner/group and ordinary permission bits. Do not silently drop
		// special bits. ACLs/xattrs and hard-link identity cannot be preserved by
		// SFTP v3 atomic replacement, so those remain outside this editor contract.
		stat, ok := old.Sys().(*sftp.FileStat)
		if !ok {
			return "SFTP_METADATA_UNAVAILABLE", nil
		}
		tmpstat, e := f.Stat()
		if e != nil {
			return sftpError(e), nil
		}
		ts, ok := tmpstat.Sys().(*sftp.FileStat)
		if !ok {
			return "SFTP_METADATA_UNAVAILABLE", nil
		}
		if stat.UID != ts.UID || stat.GID != ts.GID {
			if e = f.Chown(int(stat.UID), int(stat.GID)); e != nil {
				return sftpError(e), nil
			}
		}
		if old.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return "SFTP_SPECIAL_MODE_UNSUPPORTED", nil
		}
		if e = f.Chmod(old.Mode().Perm()); e != nil {
			return sftpError(e), nil
		}
	}
	if e = f.Close(); e != nil {
		return sftpError(e), nil
	}
	backup := ""
	if edit {
		got, err := sftpDigest(c, a.Path)
		if err != nil || got != a.Revision {
			return "SFTP_EDIT_CONFLICT", nil
		}
		backup = path.Join(path.Dir(a.Path), ".routerforge-backup-"+hex.EncodeToString(nonce[:]))
		if code := sftpEditBackup(c, a.Path, backup, a.Revision, old); code != "" {
			return code, nil
		}
		// Recheck revision and ordinary metadata AFTER the backup. No atomic CAS.
		latest, code := sftpRegular(c, a.Path, sftpMaxEdit)
		if code != "" {
			return "SFTP_EDIT_CONFLICT", nil
		}
		before, ok := old.Sys().(*sftp.FileStat)
		after, ok2 := latest.Sys().(*sftp.FileStat)
		got, err = sftpDigest(c, a.Path)
		if err != nil || got != a.Revision || !ok || !ok2 || before.UID != after.UID || before.GID != after.GID || old.Mode() != latest.Mode() || old.Size() != latest.Size() || !old.ModTime().Equal(latest.ModTime()) {
			return "SFTP_EDIT_CONFLICT", nil
		}
		e = c.PosixRename(temp, a.Path)
		if e != nil {
			return "SFTP_EDIT_OUTCOME_UNKNOWN", nil
		}
	} else {
		if code := sftpAbsent(c, a.Path); code != "" {
			return code, nil
		}
		e = c.Rename(temp, a.Path)
	}
	if e != nil {
		return sftpError(e), nil
	}
	published = true
	if edit {
		got, e := sftpDigest(c, a.Path)
		if e != nil || got != hex.EncodeToString(newDigest.Sum(nil)) {
			return "SFTP_EDIT_OUTCOME_UNKNOWN", nil
		}
		return "", sftpMessage(w, sftpResponse{ID: a.ID, Type: "done", Path: backup, Revision: got})
	}
	return "", nil
}

// Copy through the already authenticated SFTP connection. Bounded buffer, no
// shell, browser round trip or router-side temporary file. As with upload,
// standard SFTP rename must refuse existing destinations.
func sftpCopy(ctx context.Context, c *sftp.Client, w *terminalWriter, a sftpRequest) (string, error) {
	old, code := sftpRegular(c, a.Path, sftpMaxFile)
	if code != "" {
		return code, nil
	}
	if old.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return "SFTP_SPECIAL_MODE_UNSUPPORTED", nil
	}
	if code = sftpAbsent(c, a.Dest); code != "" {
		return code, nil
	}
	src, e := c.Open(a.Path)
	if e != nil {
		return sftpError(e), nil
	}
	defer src.Close()
	st, e := src.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != old.Size() || !st.ModTime().Equal(old.ModTime()) {
		return "SFTP_FILE_CHANGED", nil
	}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return "SFTP_OPERATION_FAILED", nil
	}
	temp := path.Join(path.Dir(a.Dest), ".routerforge-upload-"+hex.EncodeToString(nonce[:]))
	dst, e := c.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if e != nil {
		return sftpError(e), nil
	}
	published := false
	defer func() {
		_ = dst.Close()
		if !published {
			_ = c.Remove(temp)
		}
	}()
	if e = dst.Chmod(0600); e != nil {
		return sftpError(e), nil
	}
	buf := make([]byte, sftpChunk)
	defer clear(buf)
	var written int64
	for written < old.Size() {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		want := int64(len(buf))
		if left := old.Size() - written; left < want {
			want = left
		}
		n, e := io.ReadFull(src, buf[:int(want)])
		if e != nil || int64(n) != want {
			return "SFTP_READ_FAILED", nil
		}
		m, e := dst.Write(buf[:n])
		if e != nil || m != n {
			return "SFTP_WRITE_FAILED", nil
		}
		written += int64(m)
		if e = sftpMessage(w, sftpResponse{ID: a.ID, Type: "progress", Bytes: written, Size: old.Size()}); e != nil {
			return "", e
		}
	}
	var extra [1]byte
	if n, e := src.Read(extra[:]); n != 0 || e != io.EOF {
		return "SFTP_FILE_CHANGED", nil
	}
	st, e = src.Stat()
	if e != nil || st.Size() != old.Size() || !st.ModTime().Equal(old.ModTime()) {
		return "SFTP_FILE_CHANGED", nil
	}
	if e = dst.Chmod(old.Mode().Perm()); e != nil {
		return sftpError(e), nil
	}
	if e = dst.Close(); e != nil {
		return sftpError(e), nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if code = sftpAbsent(c, a.Dest); code != "" {
		return code, nil
	}
	if e = c.Rename(temp, a.Dest); e != nil {
		return sftpError(e), nil
	}
	published = true
	return "", nil
}

func sftpHash(ctx context.Context, c *sftp.Client, w *terminalWriter, a sftpRequest) (string, error) {
	old, code := sftpRegular(c, a.Path, sftpMaxFile)
	if code != "" {
		return code, nil
	}
	f, e := c.Open(a.Path)
	if e != nil {
		return sftpError(e), nil
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != old.Size() || !st.ModTime().Equal(old.ModTime()) {
		return "SFTP_FILE_CHANGED", nil
	}
	h := sha256.New()
	n, e := io.CopyBuffer(h, io.LimitReader(f, old.Size()+1), make([]byte, sftpChunk))
	if e != nil || n != old.Size() {
		return "SFTP_FILE_CHANGED", nil
	}
	st, e = f.Stat()
	if e != nil || st.Size() != old.Size() || !st.ModTime().Equal(old.ModTime()) {
		return "SFTP_FILE_CHANGED", nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", sftpMessage(w, sftpResponse{ID: a.ID, Type: "done", Revision: hex.EncodeToString(h.Sum(nil)), Size: n})
}

func sftpOperation(ctx context.Context, c *sftp.Client, r io.Reader, w *terminalWriter, a sftpRequest) (string, error) {
	send := func(m sftpResponse) error { m.ID = a.ID; return sftpMessage(w, m) }
	switch a.Op {
	case "list":
		p := a.Path
		if p == "" {
			var e error
			p, e = c.Getwd()
			if e != nil {
				return sftpError(e), nil
			}
		}
		if !sftpPath(p) {
			return "SFTP_PATH_UNSUPPORTED", nil
		}
		rows, e := c.ReadDirContext(ctx, p)
		if e != nil {
			return sftpError(e), nil
		}
		if len(rows) > sftpMaxEntries {
			return "SFTP_DIRECTORY_TOO_LARGE", nil
		}
		if e = send(sftpResponse{Type: "meta", Path: p}); e != nil {
			return "", e
		}
		for _, fi := range rows {
			if !sftpName(fi.Name()) {
				continue
			}
			if e = send(sftpResponse{Type: "entry", Entry: &sftpEntry{Name: fi.Name(), Kind: sftpKind(fi), Size: fi.Size(), Mode: strconv.FormatUint(uint64(fi.Mode().Perm()), 8), Modified: fi.ModTime().UTC().Format(time.RFC3339)}}); e != nil {
				return "", e
			}
		}
	case "download", "read":
		limit := sftpMaxFile
		if a.Op == "read" {
			limit = sftpMaxEdit
		}
		fi, code := sftpRegular(c, a.Path, limit)
		if code != "" {
			return code, nil
		}
		f, e := c.Open(a.Path)
		if e != nil {
			return sftpError(e), nil
		}
		defer f.Close()
		if e = send(sftpResponse{Type: "meta", Size: fi.Size()}); e != nil {
			return "", e
		}
		h := sha256.New()
		n, e := io.CopyBuffer(io.MultiWriter(w, h), io.LimitReader(f, fi.Size()), make([]byte, sftpChunk))
		if e != nil || n != fi.Size() {
			return "SFTP_READ_FAILED", nil
		}
		var extra [1]byte
		nn, ee := f.Read(extra[:])
		if nn != 0 || ee != io.EOF {
			return "SFTP_FILE_CHANGED", nil
		}
		return "", send(sftpResponse{Type: "done", Revision: hex.EncodeToString(h.Sum(nil)), Size: n})
	case "upload", "edit":
		return sftpUpload(c, r, w, a)
	case "copy":
		return sftpCopy(ctx, c, w, a)
	case "hash":
		return sftpHash(ctx, c, w, a)
	case "mkdir":
		if e := c.Mkdir(a.Path); e != nil {
			return sftpError(e), nil
		}
	case "touch":
		f, e := c.OpenFile(a.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if e != nil {
			return sftpError(e), nil
		}
		if e = f.Close(); e != nil {
			return sftpError(e), nil
		}
	case "rename":
		if code := sftpAbsent(c, a.Dest); code != "" {
			return code, nil
		}
		if e := c.Rename(a.Path, a.Dest); e != nil {
			return sftpError(e), nil
		}
	case "remove":
		fi, e := c.Lstat(a.Path)
		if e != nil {
			return sftpError(e), nil
		}
		if fi.IsDir() {
			e = c.RemoveDirectory(a.Path)
		} else {
			e = c.Remove(a.Path)
		}
		if e != nil {
			return sftpError(e), nil
		}
	case "chmod":
		fi, e := c.Lstat(a.Path)
		if e != nil {
			return sftpError(e), nil
		}
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			return "SFTP_REGULAR_FILE_REQUIRED", nil
		}
		if fi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return "SFTP_SPECIAL_MODE_UNSUPPORTED", nil
		}
		mode, _ := sftpMode(a.Mode)
		if e = c.Chmod(a.Path, mode); e != nil {
			return sftpError(e), nil
		}
	default:
		return "", errSFTPProtocol
	}
	return "", nil
}

func serveSFTP(ctx context.Context, conn net.Conn, c *sftp.Client, r io.Reader, w *terminalWriter) error {
	if e := w.state("connected", ""); e != nil {
		return e
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				if w.frame(9, nil) != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	var last uint32
	for {
		op, b, e := readTerminalFrame(r)
		if e != nil {
			return e
		}
		switch op {
		case 8:
			return nil
		case 9:
			if e = w.frame(10, b); e != nil {
				return e
			}
		case 10:
			continue
		case 1:
			var a sftpRequest
			if len(b) > 12288 {
				return errSFTPProtocol
			}
			decoded, de := contract.Decode(b)
			keys, ok := decoded.(map[string]any)
			if de != nil || !ok {
				return errSFTPProtocol
			}
			for k := range keys {
				switch k {
				case "id", "op", "path", "dest", "size", "mode", "revision":
				default:
					return errSFTPProtocol
				}
			}
			if keys["id"] == nil || keys["op"] == nil || keys["path"] == nil || strictJSON(bytes.NewReader(b), &a) != nil || !sftpValidRequest(a) || a.ID <= last {
				return errSFTPProtocol
			}
			last = a.ID
			_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
			opCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			stopOperation := context.AfterFunc(opCtx, func() {
				_ = conn.Close()
				if closer, ok := r.(io.Closer); ok {
					_ = closer.Close()
				}
			})
			code, e := sftpOperation(opCtx, c, r, w, a)
			timedOut := !stopOperation() || opCtx.Err() != nil
			cancel()
			if timedOut {
				return errSFTPProtocol
			}
			_ = conn.SetDeadline(time.Time{})
			if e != nil {
				return e
			}
			if code != "" {
				if e = sftpMessage(w, sftpResponse{ID: a.ID, Type: "error", Error: code}); e != nil {
					return e
				}
			} else if a.Op != "download" && a.Op != "read" && a.Op != "hash" && a.Op != "edit" {
				if e = sftpMessage(w, sftpResponse{ID: a.ID, Type: "done"}); e != nil {
					return e
				}
			}
		default:
			return errSFTPProtocol
		}
	}
}

func runRemoteSFTP(ctx context.Context, conn net.Conn, in sshCheckInput, r io.Reader, w *terminalWriter, mode ...string) error {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	fail := func(code string) error { return w.state("error", code) }
	if in.Profile == nil || !validSSHProfile(*in.Profile) {
		return fail("SSH_CREDENTIAL_REQUIRED")
	}
	key, e := parseTrustKey(in.Key)
	if e != nil {
		return fail("SSH_TRUST_REQUIRED")
	}
	p := in.Profile
	var auth []ssh.AuthMethod
	if p.Method == "password" {
		auth = []ssh.AuthMethod{ssh.Password(p.Password)}
	} else {
		var signer ssh.Signer
		if p.Passphrase != "" {
			signer, e = ssh.ParsePrivateKeyWithPassphrase([]byte(p.PrivateKey), []byte(p.Passphrase))
		} else {
			signer, e = ssh.ParsePrivateKey([]byte(p.PrivateKey))
		}
		if e != nil {
			return fail("SSH_PRIVATE_KEY_INVALID")
		}
		auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	}
	var changed atomic.Bool
	cfg := &ssh.ClientConfig{User: p.Username, Auth: auth, HostKeyAlgorithms: append([]string(nil), sshHostAlgorithms...), HostKeyCallback: func(_ string, _ net.Addr, remote ssh.PublicKey) error {
		if !validHostKey(remote) || !bytes.Equal(key.Marshal(), remote.Marshal()) {
			changed.Store(true)
			return errHostKeyUntrusted
		}
		return nil
	}}
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	sc, ch, req, e := ssh.NewClientConn(conn, net.JoinHostPort(in.Binding.Host, strconv.Itoa(in.Binding.Port)), cfg)
	if e != nil {
		if changed.Load() {
			return fail("SSH_HOST_KEY_CHANGED")
		}
		return fail("SSH_AUTH_OR_HANDSHAKE_FAILED")
	}
	client := ssh.NewClient(sc, ch, req)
	defer client.Close()
	if len(mode) > 0 {
		_ = conn.SetDeadline(time.Time{})
		switch mode[0] {
		case "proxy":
			return serveRFSProxy(ctx, conn, client, r, w)
		case "backup", "backup-credentials":
			return serveRFSBackup(ctx, conn, client, r, w, mode[0] == "backup-credentials")
		default:
			return errSFTPProtocol
		}
	}
	c, e := sftp.NewClient(client, sftp.MaxPacket(32768), sftp.UseConcurrentReads(false), sftp.UseConcurrentWrites(false))
	if e != nil {
		return fail("SSH_SESSION_FAILED")
	}
	defer c.Close()
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	return serveSFTP(ctx, conn, c, r, w)
}
func localSFTPHelper(mode ...string) error {
	if os.Geteuid() != 0 {
		return errSSHCredential
	}
	reader := bufio.NewReaderSize(os.Stdin, sshCredentialBodyLimit+2)
	raw, e := reader.ReadSlice('\n')
	var in terminalInput
	if e != nil || len(raw) > sshCredentialBodyLimit+1 || strictJSON(bytes.NewReader(raw), &in) != nil || !validHostBinding(in.SSH.Binding) || in.SSH.Profile == nil || !validSSHProfile(*in.SSH.Profile) {
		clear(raw)
		return errSSHCredential
	}
	clear(raw)
	w := &terminalWriter{out: os.Stdout}
	var ctx context.Context
	var cancel context.CancelFunc
	if len(mode) > 0 && mode[0] == "backup-credentials" {
		ctx, cancel = context.WithCancel(context.Background())
	} else {
		ctx, cancel = context.WithTimeout(context.Background(), terminalLifetime)
	}
	defer cancel()
	dialCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	ip, e := resolve(dialCtx, in.SSH.Binding.Host)
	if e != nil {
		return w.state("error", "RESOLVE_OR_ADDRESS_BLOCKED")
	}
	conn, e := (&net.Dialer{}).DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(in.SSH.Binding.Port)))
	if e != nil {
		return w.state("error", "TCP_FAILED")
	}
	stop()
	return runRemoteSFTP(ctx, conn, in.SSH, struct {
		io.Reader
		io.Closer
	}{reader, os.Stdin}, w, mode...)
}

// RFS proxy control uses one fixed SSH exec request, not the interactive shell.
// A request cannot choose the command, executable, path or transport credentials.
const proxyRPCCommand = "/opt/routerforge-server/manager.sh proxy rpc"
const proxyRPCRequestLimit = 32 << 10
const proxyRPCResponseLimit = 256 << 10

type proxyRPCRequest struct {
	Op                string          `json:"op"`
	Action            string          `json:"action,omitempty"`
	Name              string          `json:"name,omitempty"`
	Profile           json.RawMessage `json:"profile,omitempty"`
	Token             string          `json:"token,omitempty"`
	Confirm           bool            `json:"confirm,omitempty"`
	AckFullReload     bool            `json:"ackFullReload,omitempty"`
	AckPublicListener bool            `json:"ackPublicListener,omitempty"`
}

func validProxyRPC(raw []byte) bool {
	if len(raw) == 0 || len(raw) > proxyRPCRequestLimit || !utf8.Valid(raw) {
		return false
	}
	var a proxyRPCRequest
	if strictJSON(bytes.NewReader(raw), &a) != nil {
		return false
	}
	switch a.Op {
	case "inventory", "list", "software-inventory", "software-check-updates", "software-update-plan", "software-update-status", "software-package-status":
		return a.Action == "" && a.Name == "" && len(a.Profile) == 0 && a.Token == "" && !a.Confirm && !a.AckFullReload && !a.AckPublicListener
	case "software-apt-catalog":
		if len(a.Profile) != 0 || a.Token != "" || a.Confirm || a.AckFullReload || a.AckPublicListener || len(a.Name) > 64 || len(a.Action) == 0 || len(a.Action) > 4 {
			return false
		}
		for _, c := range a.Name {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("+.-:", c)) {
				return false
			}
		}
		if len(a.Action) > 1 && a.Action[0] == '0' {
			return false
		}
		for _, c := range a.Action {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	case "software-package-start", "software-package-plan", "software-package-reconcile":
		if a.Action != "" || len(a.Profile) != 0 || a.AckFullReload || a.AckPublicListener {
			return false
		}
		if a.Op == "software-package-reconcile" {
			return a.Name == "" && a.Token == "" && a.Confirm
		}
		switch a.Name {
		case "nginx", "nginx-common", "nginx-core", "nginx-full", "caddy", "haproxy", "restic":
		default:
			return false
		}
		if a.Op == "software-package-plan" {
			return a.Token == "" && !a.Confirm
		}
		_, e := hex.DecodeString(a.Token)
		return len(a.Token) == 64 && e == nil && a.Token == strings.ToLower(a.Token) && a.Confirm
	case "software-update-start":
		_, e := hex.DecodeString(a.Token)
		return a.Action == "" && a.Name == "" && len(a.Profile) == 0 && len(a.Token) == 64 && e == nil && a.Token == strings.ToLower(a.Token) && a.Confirm && !a.AckFullReload && !a.AckPublicListener
	case "software-journal", "software-apt-plan":
		if len(a.Name) < 1 || len(a.Name) > 120 || (!(a.Name[0] >= 'a' && a.Name[0] <= 'z') && !(a.Op == "software-apt-plan" && a.Name[0] >= '0' && a.Name[0] <= '9')) || a.Action != "" || len(a.Profile) != 0 || a.Token != "" || a.Confirm || a.AckFullReload || a.AckPublicListener {
			return false
		}
		if a.Op == "software-apt-plan" && strings.Contains(a.Name, ":") {
			parts := strings.Split(a.Name, ":")
			if len(parts) != 2 || parts[0] == "" || len(parts[1]) == 0 || len(parts[1]) > 32 {
				return false
			}
			for i, c := range parts[1] {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && c == '-') {
					return false
				}
			}
		}
		for _, c := range a.Name {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '+' || c == ':' && a.Op == "software-apt-plan") {
				return false
			}
		}
		return true // exact supported unit/package is revalidated by RFS
	case "software-service-plan", "software-service-apply", "software-service-reconcile":
		if a.Name != "nginx.service" || len(a.Profile) != 0 || a.AckFullReload || a.AckPublicListener {
			return false
		}
		if a.Op == "software-service-reconcile" {
			return a.Action == "" && a.Token == "" && a.Confirm
		}
		if a.Action != "start" && a.Action != "stop" && a.Action != "restart" {
			return false
		}
		if a.Op == "software-service-plan" {
			return a.Token == "" && !a.Confirm
		}
		_, e := hex.DecodeString(a.Token)
		return len(a.Token) == 64 && e == nil && a.Token == strings.ToLower(a.Token) && a.Confirm
	case "recover":
		return a.Action == "" && a.Name == "" && len(a.Profile) == 0 && a.Token == "" && a.Confirm && a.AckFullReload && a.AckPublicListener
	case "plan", "apply":
		if a.Action != "upsert" && a.Action != "disable" && a.Action != "remove" {
			return false
		}
		if len(a.Name) < 1 || len(a.Name) > 40 || a.Name[0] < 'a' || a.Name[0] > 'z' {
			return false
		}
		for _, c := range a.Name {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
		if (a.Action == "upsert") != (len(a.Profile) > 0) {
			return false
		}
		if a.Op == "plan" {
			return a.Token == "" && !a.Confirm && !a.AckFullReload && !a.AckPublicListener
		}
		_, e := hex.DecodeString(a.Token)
		return len(a.Token) == 64 && e == nil && a.Token == strings.ToLower(a.Token) && a.Confirm && a.AckFullReload
	default:
		return false
	}
}

type proxyRPCBuffer struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *proxyRPCBuffer) Write(p []byte) (int, error) {
	if len(p) > proxyRPCResponseLimit-b.buf.Len() {
		b.overflow = true
		return 0, errors.New("PROXY_RESPONSE_LIMIT")
	}
	return b.buf.Write(p)
}

func serveRFSProxy(ctx context.Context, conn net.Conn, client *ssh.Client, r io.Reader, w *terminalWriter) error {
	if e := w.state("connected", ""); e != nil {
		return e
	}
	op, raw, e := readTerminalFrame(r)
	if e != nil {
		return e
	}
	if op != 1 || !validProxyRPC(raw) {
		return w.state("error", "PROXY_REQUEST_INVALID")
	}
	defer clear(raw)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_ = conn.SetDeadline(time.Now().Add(4 * time.Minute))
	session, e := client.NewSession()
	if e != nil {
		return w.state("error", "PROXY_SSH_SESSION_FAILED")
	}
	defer session.Close()
	// Strict bounded JSON is delivered on stdin; browser fields are never
	// interpolated into the command string or a shell expression.
	session.Stdin = bytes.NewReader(raw)
	var out proxyRPCBuffer
	session.Stdout = &out
	session.Stderr = io.Discard
	if e = session.Run(proxyRPCCommand); e != nil || out.overflow {
		return w.state("error", "PROXY_REMOTE_RPC_FAILED_OR_OUTCOME_UNKNOWN")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var envelope struct {
		SchemaVersion int             `json:"schemaVersion"`
		OK            *bool           `json:"ok"`
		Data          json.RawMessage `json:"data"`
		Error         string          `json:"error"`
	}
	if strictJSON(bytes.NewReader(out.buf.Bytes()), &envelope) != nil || envelope.SchemaVersion != 1 || envelope.OK == nil || (*envelope.OK && len(envelope.Data) == 0) || (!*envelope.OK && envelope.Error == "") {
		return w.state("error", "PROXY_REMOTE_RPC_INVALID_OR_RFS_UPDATE_REQUIRED")
	}
	if _, e = w.Write(out.buf.Bytes()); e != nil {
		return e
	}
	if e = w.state("closed", ""); e != nil {
		return e
	}
	return w.frame(8, []byte{3, 232})
}

// Backup RPC uses the established SSH identity, separate workspace slot and one
// fixed remote executable. The credentials endpoint is HTTPS-origin only.
const backupRPCCommand = "/opt/routerforge-server/manager.sh backup rpc"

func validBackupRPC(raw []byte, credentialRoute bool) bool {
	if len(raw) == 0 || len(raw) > proxyRPCRequestLimit {
		return false
	}
	decoded, err := contract.Decode(raw)
	m, ok := decoded.(map[string]any)
	if err != nil || !ok {
		return false
	}
	a, ok := m["action"].(string)
	if !ok {
		return false
	}
	if a == "recovery-stage-start" {
		storage, sok := m["storage"].(string)
		id, iok := m["id"].(string)
		key, present := m["key"]
		if len(m) != 4 || !sok || !portableStorage(storage) || !iok || len(id) != 32 || strings.ToLower(id) != id || !present {
			return false
		}
		if _, err := hex.DecodeString(id); err != nil {
			return false
		}
		if key == nil {
			return !credentialRoute
		}
		v, ok := key.(string)
		if !credentialRoute || !ok || len(v) != 64 {
			return false
		}
		_, err := hex.DecodeString(v)
		return err == nil
	}
	if a == "portable-export-start" {
		_, _, valid := portableRequest(raw)
		return credentialRoute && valid
	}
	if a == "portable-list" && len(m) == 2 {
		storage, ok := m["storage"].(string)
		return !credentialRoute && ok && portableStorage(storage)
	}
	if a == "rff-pin" || a == "rff-unpin" || a == "rff-delete" {
		storage, sok := m["storage"].(string)
		id, iok := m["id"].(string)
		if credentialRoute || len(m) != 3 || !sok || !portableStorage(storage) || !iok || len(id) != 32 || strings.ToLower(id) != id {
			return false
		}
		_, err := hex.DecodeString(id)
		return err == nil
	}
	secretRoute := a == "profile-add" || a == "profile-update" || a == "sftp-browse"
	if a == "task-save" {
		spec, ok := m["spec"].(map[string]any)
		if !ok {
			return false
		}
		if key := spec["key"]; key != nil {
			v, ok := key.(string)
			if !ok || len(v) != 64 || spec["format"] != "rff" || spec["encrypted"] != true {
				return false
			}
			if _, err := hex.DecodeString(v); err != nil {
				return false
			}
			secretRoute = true
		}
	}
	if secretRoute != credentialRoute {
		return false
	}
	keys := map[string][]string{
		"capabilities": {}, "profiles": {}, "tasks": {}, "inventory": {}, "runs": {}, "history": {}, "scheduler-status": {}, "portable-list": {},
		"snapshots": {"profile"}, "run": {"id"}, "start": {"task"}, "check": {"profile"}, "restore": {"profile", "snapshot"}, "cancel": {"id"},
		"profile-update": {"spec"}, "profile-label": {"id", "label"}, "profile-enable": {"id", "enabled"}, "profile-remove": {"id"}, "profile-check": {"id"}, "task-enable": {"id", "enabled"}, "task-delete": {"id"},
		"task-save": {"spec"}, "profile-add": {"spec"}, "sftp-probe": {"spec"}, "sftp-browse": {"spec"}, "scheduler-set": {"enabled"}, "retention-preview": {"task"},
	}
	fields, ok := keys[a]
	if !ok || len(m) != len(fields)+1 {
		return false
	}
	for _, key := range fields {
		v, ok := m[key]
		if !ok {
			return false
		}
		switch key {
		case "spec":
			x, ok := v.(map[string]any)
			if !ok || len(x) == 0 {
				return false
			}
			// Validate the full nested profile/task on the server, not via a shell.
		case "enabled":
			if _, ok := v.(bool); !ok {
				return false
			}
		default:
			value, ok := v.(string)
			if !ok || value == "" {
				return false
			}
			if key == "label" {
				if utf8.RuneCountInString(value) > 80 || strings.ContainsAny(value, "\r\n\x00") {
					return false
				}
			} else if (key == "id" && (a == "run" || a == "cancel")) || key == "snapshot" {
				n := 32
				if key == "snapshot" {
					n = 64
				}
				if len(value) != n || strings.ToLower(value) != value {
					return false
				}
				if _, e := hex.DecodeString(value); e != nil {
					return false
				}
			} else {
				if len(value) > 48 {
					return false
				}
				for i, c := range value {
					if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || i > 0 && (c == '_' || c == '-')) {
						return false
					}
				}
			}
		}
	}
	return true
}

func serveRFSBackup(ctx context.Context, conn net.Conn, client *ssh.Client, r io.Reader, w *terminalWriter, credentials bool) error {
	if e := w.state("connected", ""); e != nil {
		return e
	}
	op, raw, e := readTerminalFrame(r)
	if e != nil {
		return e
	}
	defer clear(raw)
	if op == 1 && credentials {
		if action, size, ok := portableRequest(raw); ok && action != "portable-export-start" {
			return servePortableBackup(ctx, conn, client, r, w, raw, action, size)
		}
	}
	if op != 1 || !validBackupRPC(raw, credentials) {
		return w.state("error", "BACKUP_REQUEST_INVALID")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_ = conn.SetDeadline(time.Now().Add(4 * time.Minute))
	session, e := client.NewSession()
	if e != nil {
		return w.state("error", "BACKUP_SSH_SESSION_FAILED")
	}
	defer session.Close()
	session.Stdin = bytes.NewReader(raw)
	var out proxyRPCBuffer
	session.Stdout = &out
	session.Stderr = io.Discard
	if e = session.Run(backupRPCCommand); e != nil || out.overflow {
		return w.state("error", "BACKUP_REMOTE_RPC_FAILED_OR_OUTCOME_UNKNOWN")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var envelope struct {
		OK     *bool           `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if strictJSON(bytes.NewReader(out.buf.Bytes()), &envelope) != nil || envelope.OK == nil || (*envelope.OK && len(envelope.Result) == 0) || (!*envelope.OK && envelope.Error == "") {
		return w.state("error", "BACKUP_REMOTE_RPC_INVALID_OR_RFS_UPDATE_REQUIRED")
	}
	if _, e = w.Write(out.buf.Bytes()); e != nil {
		return e
	}
	if e = w.state("closed", ""); e != nil {
		return e
	}
	return w.frame(8, []byte{3, 232})
}

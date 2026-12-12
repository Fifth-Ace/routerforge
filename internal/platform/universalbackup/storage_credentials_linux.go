//go:build linux

package universalbackup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const storageCredentialKey = "storage-credential.key"

func (s Store) storageCredentialCipher(allowCreate bool) (cipher.AEAD, error) {
	d, err := s.dir(allowCreate)
	if err != nil {
		return nil, fmt.Errorf("credential directory: %w", err)
	}
	defer d.Close()
	f, err := privateFile(d, storageCredentialKey)
	if os.IsNotExist(err) && allowCreate {
		var key [32]byte
		defer clear(key[:])
		if _, err := rand.Read(key[:]); err != nil {
			return nil, err
		}
		var temp *os.File
		temp, err = os.CreateTemp(fdPath(d), ".storage-key-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(temp.Name())
		err = writeFull(temp, key[:])
		if err == nil {
			err = temp.Sync()
		}
		closeErr := temp.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if err := os.Link(temp.Name(), filepath.Join(fdPath(d), storageCredentialKey)); err != nil && !os.IsExist(err) {
			return nil, err
		}
		if err := os.Remove(temp.Name()); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err := d.Sync(); err != nil {
			return nil, err
		}
		f, err = privateFile(d, storageCredentialKey)
	}
	if err != nil {
		return nil, fmt.Errorf("credential file: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 33))
	defer clear(raw)
	if err != nil || len(raw) != 32 {
		return nil, ErrStorage
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealStorageCredential stores only authenticated ciphertext in a profile.
// The local key and profile are included together only in encrypted full copies.
func (s Store) SealStorageCredential(id string, plain []byte) ([]byte, error) {
	if !scheduleDigest.MatchString(id) || len(plain) == 0 || len(plain) > 512 {
		return nil, ErrStorage
	}
	aead, err := s.storageCredentialCipher(true)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, []byte("routerforge-smb-v1:"+id)), nil
}

func (s Store) OpenStorageCredential(id string, sealed []byte) ([]byte, error) {
	if !scheduleDigest.MatchString(id) || len(sealed) > 560 {
		return nil, ErrStorage
	}
	aead, err := s.storageCredentialCipher(false)
	if err != nil {
		return nil, err
	}
	n := aead.NonceSize()
	if len(sealed) <= n+aead.Overhead() {
		return nil, ErrStorage
	}
	return aead.Open(nil, sealed[:n], sealed[n:], []byte("routerforge-smb-v1:"+id))
}

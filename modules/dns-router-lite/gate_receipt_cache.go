package lite

import (
	"bytes"
	"os"
)

// Cache only a receipt that this process durably wrote successfully. On a
// restart, failed sync, replacement, or changed content, perform the original
// atomic write again. The protected ownership path remains the source of truth.
type gateReceiptCache struct {
	path string
	info os.FileInfo
}

func (c *gateReceiptCache) matches(path string, data []byte) bool {
	if c.info == nil || c.path != path {
		return false
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0600 ||
		before.Size() != int64(len(data)) || !os.SameFile(c.info, before) ||
		!before.ModTime().Equal(c.info.ModTime()) {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, data) {
		return false
	}
	after, err := os.Lstat(path)
	return err == nil && os.SameFile(before, after) && before.Size() == after.Size() &&
		before.Mode() == after.Mode() && before.ModTime().Equal(after.ModTime())
}

func (c *gateReceiptCache) persist(path string, data []byte, write func(string, []byte) error) error {
	if c.matches(path, data) {
		return nil
	}
	c.path, c.info = "", nil
	if err := write(path, data); err != nil {
		return err
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm() == 0600 && fi.Size() == int64(len(data)) {
		c.path, c.info = path, fi
	}
	return nil
}

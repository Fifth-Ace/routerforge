package main

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

type f11SmartSample struct {
	At       time.Time         `json:"at"`
	Health   string            `json:"health"`
	Counters map[string]uint64 `json:"counters"`
}

func f11StableID(id string, ids []string) bool {
	if !strings.HasPrefix(id, "hw:") || len(id) <= 3 {
		return false
	}
	n := 0
	for _, v := range ids {
		if v == id {
			n++
		}
	}
	return n == 1
}
func f11SmartKey(id string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(id))) }
func f11SmartAppend(doc *doctorHistoryDocument, id string, s f11SmartSample) {
	if doc.SmartHistoryF11 == nil {
		doc.SmartHistoryF11 = map[string][]f11SmartSample{}
	}
	key := f11SmartKey(id)
	p := doc.SmartHistoryF11[key]
	if n := len(p); n > 0 && !s.At.After(p[n-1].At) {
		return
	}
	p = append(p, s)
	if len(p) > 32 {
		p = p[len(p)-32:]
	}
	doc.SmartHistoryF11[key] = p
	f11PruneSMART(doc)
}
func f11PruneSMART(doc *doctorHistoryDocument) {
	keys := []string{}
	for k, p := range doc.SmartHistoryF11 {
		if len(k) != 64 || len(p) == 0 {
			delete(doc.SmartHistoryF11, k)
			continue
		}
		if len(p) > 32 {
			doc.SmartHistoryF11[k] = p[len(p)-32:]
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := doc.SmartHistoryF11[keys[i]], doc.SmartHistoryF11[keys[j]]
		if a[len(a)-1].At.Equal(b[len(b)-1].At) {
			return keys[i] < keys[j]
		}
		return a[len(a)-1].At.After(b[len(b)-1].At)
	})
	if len(keys) > 8 {
		for _, k := range keys[8:] {
			delete(doc.SmartHistoryF11, k)
		}
	}
}
func f11CurrentDiskIDs() []string {
	ids := []string{}
	for _, d := range userBlockDevices(readAllBlockDevices(nil)) {
		ids = append(ids, doctorDiskID(d.Name))
	}
	return ids
}

type f11SMBEvidence struct {
	TCP445Listening *bool    `json:"tcp445_listening"`
	Mounts          []string `json:"mounted_clients"`
	Scope           string   `json:"scope"`
}

func f11SMBListen(r io.Reader) (bool, bool) {
	s := bufio.NewScanner(io.LimitReader(r, 256<<10))
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) > 3 && strings.HasSuffix(f[1], ":01BD") && f[3] == "0A" {
			return true, true
		}
	}
	return false, s.Err() == nil
}
func f11SMB(mounts []storageMount) f11SMBEvidence {
	r := f11SMBEvidence{Mounts: []string{}, Scope: "local-mount-and-listener-only"}
	known := 0
	listening := false
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, e := os.Open(path)
		if e != nil {
			continue
		}
		found, ok := f11SMBListen(f)
		f.Close()
		if ok {
			known++
		}
		listening = listening || found
	}
	if listening || known == 2 {
		r.TCP445Listening = &listening
	}
	for _, m := range mounts {
		if (m.FSType == "cifs" || m.FSType == "smb3" || m.FSType == "smbfs") && len(r.Mounts) < 16 {
			r.Mounts = append(r.Mounts, m.Mount)
		}
	}
	sort.Strings(r.Mounts)
	return r
}

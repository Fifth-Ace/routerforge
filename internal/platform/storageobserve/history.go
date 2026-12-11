package storageobserve

import (
	"strings"
	"time"
)

// One sampled interval per five-minute bucket, never interpolate missing I/O.
type IOPoint struct {
	At time.Time `json:"at"`
	IO IO        `json:"io"`
}

func appendIOF11(points []IOPoint, now time.Time, current *IO) []IOPoint {
	p := []IOPoint{}
	for _, v := range points {
		if !v.At.Before(now.Add(-24*time.Hour)) && !v.At.After(now) {
			p = append(p, v)
		}
	}
	if current != nil && (len(p) == 0 || now.Sub(p[len(p)-1].At) >= 5*time.Minute) {
		p = append(p, IOPoint{At: now, IO: *current})
	}
	if len(p) > 288 {
		p = p[len(p)-288:]
	}
	return p
}

// Preserve capacity history for a continuously observed unique hardware ID
// when Linux changes its device path; never carry counter baselines over a rename.
func remapMountKeyF11(key, dev string) string {
	if !strings.HasPrefix(key, "/dev/"+dev) {
		return key
	}
	suffix := strings.TrimPrefix(key, "/dev/"+dev)
	i := strings.IndexByte(suffix, '|')
	if i < 0 {
		return key
	}
	part := suffix[:i]
	for _, c := range part {
		if c != 'p' && (c < '0' || c > '9') {
			return key
		}
	}
	return "partition:" + part + suffix[i:]
}

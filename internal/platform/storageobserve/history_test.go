package storageobserve

import (
	"testing"
	"time"
)

func TestF11RenameContinuity(t *testing.T) {
	var tr Tracker
	now := time.Unix(1000, 0)
	tr.Observe(now, map[string]string{"sda": "hw:a"}, map[string]Counters{"sda": {}}, map[string][]Mount{"sda": {{"/dev/sda1|/opt", 1000, 800}}})
	o := tr.Observe(now.Add(15*time.Minute), map[string]string{"sdb": "hw:a"}, map[string]Counters{"sdb": {Reads: 2}}, map[string][]Mount{"sdb": {{"/dev/sdb1|/opt", 1000, 700}}})["sdb"]
	if o.IO != nil || len(o.Capacity["/dev/sdb1|/opt"].Points) != 2 {
		t.Fatal(o)
	}
	tr.Observe(now.Add(16*time.Minute), map[string]string{"sdb": "hw:a", "sdc": "hw:a"}, nil, nil)
	o = tr.Observe(now.Add(30*time.Minute), map[string]string{"sdb": "hw:a"}, nil, map[string][]Mount{"sdb": {{"/dev/sdb1|/opt", 1000, 600}}})["sdb"]
	if len(o.Capacity["/dev/sdb1|/opt"].Points) != 1 {
		t.Fatal("ambiguous identity inherited")
	}
}
func TestF11IOHistoryBound(t *testing.T) {
	var p []IOPoint
	now := time.Unix(1000, 0)
	for i := 0; i < 300; i++ {
		p = appendIOF11(p, now.Add(time.Duration(i)*5*time.Minute), &IO{ReadBPS: 1})
	}
	if len(p) != 288 {
		t.Fatal(len(p))
	}
	p = appendIOF11(p, now.Add(50*time.Hour), nil)
	if len(p) != 0 {
		t.Fatal("stale points")
	}
}

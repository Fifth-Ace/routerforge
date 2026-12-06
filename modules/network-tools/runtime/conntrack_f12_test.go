package main

import "testing"

func TestF12ConntrackCount(t *testing.T) {
	for _, raw := range []string{"", "bad", "-1"} {
		if parseConntrackCountF12(raw) != nil {
			t.Fatal(raw)
		}
	}
	for _, tc := range []struct {
		raw  string
		want int
	}{{"0\n", 0}, {"16384", 16384}} {
		p := parseConntrackCountF12(tc.raw)
		if p == nil || *p != tc.want {
			t.Fatal(tc, p)
		}
	}
}

package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestF11SmartHistory(t *testing.T) {
	if f11StableID("hw:a", []string{"hw:a", "hw:a"}) || f11StableID("volatile:sda", []string{"volatile:sda"}) || !f11StableID("hw:a", []string{"hw:a"}) {
		t.Fatal("identity")
	}
	var d doctorHistoryDocument
	now := time.Unix(1, 0)
	for i := 0; i < 40; i++ {
		f11SmartAppend(&d, "hw:a", f11SmartSample{At: now.Add(time.Duration(i) * time.Minute)})
	}
	if len(d.SmartHistoryF11[f11SmartKey("hw:a")]) != 32 {
		t.Fatal("sample limit")
	}
	for i := 0; i < 12; i++ {
		f11SmartAppend(&d, fmt.Sprintf("hw:%d", i), f11SmartSample{At: now.Add(time.Hour + time.Duration(i)*time.Minute)})
	}
	if len(d.SmartHistoryF11) != 8 {
		t.Fatal("disk limit")
	}
}
func TestF11SMBListener(t *testing.T) {
	if v, ok := f11SMBListen(strings.NewReader(" 0: 00000000:01BD 00000000:0000 0A 0\n")); !v || !ok {
		t.Fatal(v, ok)
	}
	if v, _ := f11SMBListen(strings.NewReader(" 0: 00000000:01BD 00000000:0000 01 0\n")); v {
		t.Fatal("connection not listener")
	}
}

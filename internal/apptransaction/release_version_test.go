package apptransaction

import (
	"reflect"
	"testing"
)

func TestReleaseChannelTransitionDecisions(t *testing.T) {
	dev := "1~dev.r1560.4188c19c0a6e"
	for _, tc := range []struct {
		channel, from, to string
		force, ok         bool
	}{
		{"dev", "1.1.0~beta.1", dev, true, true},
		{"dev", "1.0.1~beta.1", dev, true, true},
		{"dev", "1.0.0", dev, true, true},
		{"dev", "0.15.0~beta.6", dev, false, true},
		{"dev", "1~dev.r1551.66e6c2f3d506", dev, false, true},
		{"dev", "1~dev.r1561.4188c19c0a6e", dev, false, false},
		{"dev", "1~dev.r1560.aaaaaaaaaaaa", dev, false, false},
		{"dev", "unknown", dev, false, false},
		{"beta", dev, "1.0.1~beta.1", false, true},
		{"beta", "1.0.0", "1.0.1~beta.1", false, true},
		{"beta", "1.1.0", "1.1.0~beta.1", true, true},
		{"beta", "1.1.0~beta.2", "1.1.0~beta.1", false, false},
		{"beta", "1.1.0~beta.1", "1.1.0~beta.2", false, true},
		{"beta", "1.1.0~beta.1", "1.1.0", false, true},
		{"beta", "1.1.0", "1.0.0", false, false},
		{"stable", dev, "1.0.0", false, true},
		{"stable", "1.1.0~beta.1", "1.0.0", true, true},
		{"stable", "1.1.0", "1.0.0", false, false},
		{"stable", "1.0.0", "1.1.0~beta.1", false, false},
	} {
		force, err := ReleaseUpgradeDecision(tc.channel, tc.from, tc.to)
		if force != tc.force || (err == nil) != tc.ok {
			t.Fatalf("%+v: %v / %v", tc, force, err)
		}
	}
	if _, e := admittedReleaseUpgrade("dev", "1.1.0~beta.1", dev, ""); e == nil {
		t.Fatal("unconfirmed downgrade")
	}
	if _, e := admittedReleaseUpgrade("dev", "1.1.0~beta.2", dev, "1.1.0~beta.1"); e == nil {
		t.Fatal("source drift")
	}
	if force, e := admittedReleaseUpgrade("dev", "1.1.0~beta.1", dev, "1.1.0~beta.1"); e != nil || !force {
		t.Fatal(force, e)
	}
	if !reflect.DeepEqual(ReleaseInstallArgs(true, "/opt/tmp/exact.ipk"), []string{"--force-downgrade", "install", "/opt/tmp/exact.ipk"}) || !reflect.DeepEqual(ReleaseInstallArgs(false, "/opt/tmp/exact.ipk"), []string{"install", "/opt/tmp/exact.ipk"}) {
		t.Fatal("unexpected OPKG arguments")
	}
}

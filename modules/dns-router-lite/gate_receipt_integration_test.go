package lite

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestGateReceiptCacheWiredToKernel(t *testing.T) {
	g, _, k := gateFixture(t)
	if err := g.Enable(context.Background(), "192.168.10.1:55358"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(k.OwnershipPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if err = g.Reconcile(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.Lstat(k.OwnershipPath)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("unchanged durable receipt rewritten: %v", err)
	}
	if err = g.Disable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(k.OwnershipPath); !os.IsNotExist(err) {
		t.Fatalf("receipt not removed: %v", err)
	}
	if err = g.Enable(context.Background(), "192.168.10.1:55358"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(k.OwnershipPath); err != nil {
		t.Fatal(err)
	}
	g.SetProbe(func(context.Context, string, GatePlan) error { return context.DeadlineExceeded })
	err = g.Reconcile(context.Background(), false)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "gate listener readiness") {
		t.Fatalf("lost stage or cause: %v", err)
	}
}

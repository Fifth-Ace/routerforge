//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRouterForgeReleaseArgsInstallUsesChannelDecisionForExistingPackage(t *testing.T) {
	got, err := routerForgeReleaseArgs("install", "routerforge-server-manager", "/tmp/server.ipk", "dev", "1.3.0~beta.1", "1~dev.r1763.abcdefabcdef", "1.3.0~beta.1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--force-downgrade", "install", "/tmp/server.ipk"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}

func TestRouterForgeReleaseArgsInstallVerifiesExistingTarget(t *testing.T) {
	got, err := routerForgeReleaseArgs("install", "routerforge-dns", "/tmp/dns.ipk", "dev", "1~dev.r1762.abcdefabcdef", "1~dev.r1763.abcdefabcdef", "1~dev.r1762.abcdefabcdef")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"install", "/tmp/dns.ipk"}) {
		t.Fatalf("got %#v", got)
	}
	got, err = routerForgeReleaseArgs("install", "routerforge-dns", "/tmp/dns.ipk", "dev", "1~dev.r1763.abcdefabcdef", "1~dev.r1763.abcdefabcdef", "1~dev.r1763.abcdefabcdef")
	if err != nil || got != nil {
		t.Fatalf("same installed target was not treated as complete: args=%#v err=%v", got, err)
	}
}

func TestRouterForgeReleaseArgsUpdateRejectsCatalogDrift(t *testing.T) {
	if _, err := routerForgeReleaseArgs("update", "routerforge-dns", "/tmp/dns.ipk", "dev", "1~dev.r1762.abcdefabcdef", "1~dev.r1763.abcdefabcdef", "1~dev.r1761.abcdefabcdef"); err == nil || !strings.Contains(err.Error(), "installed release version changed") {
		t.Fatalf("catalog drift was accepted: %v", err)
	}
}

func fakePIDOf(t *testing.T, exit string, output string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pidof")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+"printf '%s' '"+output+"'\nexit "+exit+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func shortRuntimeTestDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rfh2-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestLegacyServerManagerCleanupRemovesOnlyProvenStaleRuntime(t *testing.T) {
	dir := shortRuntimeTestDir(t)
	socket := filepath.Join(dir, "routerforge-server-manager.sock")
	pid := filepath.Join(dir, "server-manager.pid")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pid, []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanStaleServerManagerRuntime(fakePIDOf(t, "1", ""), socket, pid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(socket); !os.IsNotExist(err) {
		t.Fatalf("stale socket remains: %v", err)
	}
	if _, err := os.Lstat(pid); !os.IsNotExist(err) {
		t.Fatalf("stale pid remains: %v", err)
	}
}

func TestLegacyServerManagerUpgradeAllowsRunningService(t *testing.T) {
	dir := shortRuntimeTestDir(t)
	socket := filepath.Join(dir, "routerforge-server-manager.sock")
	pid := filepath.Join(dir, "server-manager.pid")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.WriteFile(pid, []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanStaleServerManagerRuntime(fakePIDOf(t, "1", ""), socket, pid); err == nil {
		t.Fatal("live socket was accepted as stale")
	}
	if _, err := os.Lstat(socket); err != nil {
		t.Fatalf("live socket was removed: %v", err)
	}
	if err := cleanStaleServerManagerRuntime(fakePIDOf(t, "0", "123\n"), socket, pid); err != nil {
		t.Fatalf("running service blocked update preflight: %v", err)
	}
	if _, err := os.Lstat(socket); err != nil {
		t.Fatalf("running service socket was removed: %v", err)
	}
	if _, err := os.Lstat(pid); err != nil {
		t.Fatalf("running service pid was removed: %v", err)
	}
}

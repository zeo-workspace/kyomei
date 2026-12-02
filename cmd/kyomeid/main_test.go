package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

func sandboxVault(t *testing.T) *vault.Store {
	t.Helper()
	root := t.TempDir()
	paths := platform.Paths{VaultFile: filepath.Join(root, "data", "v.json"), KeyFile: filepath.Join(root, "cfg", "k")}
	t.Setenv("KYOMEI_VAULT", paths.VaultFile)
	t.Setenv("KYOMEI_KEY", paths.KeyFile)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg-data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	return vault.New(paths)
}

func epochOf(t *testing.T, store *vault.Store) uint64 {
	t.Helper()
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}

	return state.Epoch
}

// Found by the 2026-12-02 smoke test: a kyomeid that cannot bind -- another
// one already serves the port -- must exit without advancing the epoch.
func TestABusyPortLeavesTheEpochAlone(t *testing.T) {
	store := sandboxVault(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()

	if code := run(context.Background(), []string{"--listen", busy.Addr().String()}, io.Discard); code != exitError {
		t.Fatalf("exit %d, want 1", code)
	}
	if epoch := epochOf(t, store); epoch != 0 {
		t.Errorf("epoch = %d after a failed bind, want 0", epoch)
	}
}

func TestServeTakesTheRoleAndStopsCleanly(t *testing.T) {
	store := sandboxVault(t)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	_ = free.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"--listen", addr, "--check-every", "1h"}, io.Discard) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/readyz")
		if err == nil {
			_ = resp.Body.Close()

			break
		}
		if time.Now().After(deadline) {
			t.Fatal("kyomeid did not come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if epoch := epochOf(t, store); epoch != 1 {
		t.Errorf("epoch = %d after start, want 1", epoch)
	}
	cancel()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d on a clean stop, want 0", code)
	}
}

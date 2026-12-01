package main

// `kyomei forget --config-dir DIR` -- drop one directory from the redelivery
// list, and nothing else. Asked 2026-12-01: Zeo's subscription e2e delivers a
// badge into a scratch directory and deletes it afterwards, which left the
// vault holding a delivery for a directory that no longer exists. `redeliver`
// does forget vanished directories, but it also renews an account whose token
// has under an hour left and rewrites every other directory's badge -- more
// than a caller cleaning up after itself should trigger.
//
// Exit codes (06-interfaces.md §1.1): 0 forgotten, 2 the directory was not on
// the list, 1 a malformed command line.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/vault"
)

// recordDeliveries puts dirs on the redelivery list, each for account 1.
func (h *cliHost) recordDeliveries(t *testing.T, dirs ...string) {
	t.Helper()
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		for _, dir := range dirs {
			st.RecordDelivery(dir, 1)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (h *cliHost) deliveryDirs(t *testing.T) []string {
	t.Helper()
	state, err := h.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(state.Deliveries))
	for _, d := range state.Deliveries {
		dirs = append(dirs, d.ConfigDir)
	}

	return dirs
}

func TestForgetCommandDropsOnlyTheNamedDirectory(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	gone := filepath.Join(h.root, "scratch-e2e")
	kept := filepath.Join(h.root, "jail", "claude")
	if err := os.MkdirAll(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	keptBadge := filepath.Join(kept, ".credentials.json")
	writeCLIFile(t, keptBadge, map[string]any{"claudeAiOauth": cliBadge(cliToken("sk-ant-oat01-", "a"))})
	h.recordDeliveries(t, gone, kept)
	before, err := os.ReadFile(keptBadge)
	if err != nil {
		t.Fatal(err)
	}
	vaultBefore, err := os.ReadFile(os.Getenv("KYOMEI_VAULT"))
	if err != nil {
		t.Fatal(err)
	}
	accountsBefore := mustRead(t, h.store).Accounts

	code, stdout, stderr := runCLIWith(context.Background(), "forget", "--config-dir", gone)
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	if strings.TrimSpace(stdout) != gone {
		t.Errorf("stdout = %q, want the forgotten directory", stdout)
	}
	if got := h.deliveryDirs(t); !slices.Equal(got, []string{kept}) {
		t.Errorf("deliveries = %v, want only %s", got, kept)
	}
	after, err := os.ReadFile(keptBadge)
	if err != nil || !bytes.Equal(before, after) {
		t.Error("forget touched another directory's badge")
	}
	if got := mustRead(t, h.store).Accounts; !slices.EqualFunc(got, accountsBefore, sameAccount) {
		t.Error("forget changed an account: it must never renew")
	}
	vaultAfter, err := os.ReadFile(os.Getenv("KYOMEI_VAULT"))
	if err != nil || bytes.Equal(vaultBefore, vaultAfter) {
		t.Error("the vault file was not rewritten without the delivery")
	}
}

func TestForgetCommandMatchesTheCleanedPath(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := filepath.Join(h.root, "a", "b")
	h.recordDeliveries(t, dir)

	code, _, stderr := runCLIWith(context.Background(), "forget", "--config-dir", filepath.Join(h.root, "a", ".", "b")+"/")
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	if got := h.deliveryDirs(t); len(got) != 0 {
		t.Errorf("deliveries = %v, want none", got)
	}
}

func TestForgetCommandUnknownDirectoryExitsTwo(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	kept := filepath.Join(h.root, "jail", "claude")
	h.recordDeliveries(t, kept)

	code, stdout, stderr := runCLIWith(context.Background(), "forget", "--config-dir", filepath.Join(h.root, "never-delivered"))
	if code != exitNothing {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitNothing, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	if got := h.deliveryDirs(t); !slices.Equal(got, []string{kept}) {
		t.Errorf("deliveries = %v, want %s untouched", got, kept)
	}
}

func TestForgetCommandNeedsConfigDir(t *testing.T) {
	newCLIHost(t, false)

	code, _, stderr := runCLIWith(context.Background(), "forget")
	if code != exitError || !strings.Contains(stderr, "forget needs --config-dir") {
		t.Fatalf("exit %d, stderr %q; want exit %d naming --config-dir", code, stderr, exitError)
	}
}

func mustRead(t *testing.T, store *vault.Store) *vault.State {
	t.Helper()
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}

	return state
}

// sameAccount compares what a renewal would change: the stored OAuth block.
func sameAccount(a, b vault.Account) bool {
	return a.Number == b.Number && bytes.Equal(a.OAuth, b.OAuth)
}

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

// forgetFixture is seededVault's two accounts plus the deliveries a test names;
// seededVault's own /jail/claude delivery is dropped so each test states its list.
func forgetFixture(t *testing.T, dirs ...string) *vault.Store {
	t.Helper()
	store := seededVault(t)
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.ForgetDelivery("/jail/claude")
		for _, dir := range dirs {
			st.RecordDelivery(dir, 1)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return store
}

func deliveryDirs(t *testing.T, store *vault.Store) []string {
	t.Helper()
	state := mustRead(t, store)
	dirs := make([]string, 0, len(state.Deliveries))
	for _, d := range state.Deliveries {
		dirs = append(dirs, d.ConfigDir)
	}

	return dirs
}

func TestForgetCommandDropsOnlyTheNamedDirectory(t *testing.T) {
	root := t.TempDir()
	gone := filepath.Join(root, "scratch-e2e")
	kept := filepath.Join(root, "jail", "claude")
	if err := os.MkdirAll(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	keptBadge := filepath.Join(kept, ".credentials.json")
	if err := os.WriteFile(keptBadge, []byte(`{"claudeAiOauth":{"accessToken":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := forgetFixture(t, gone, kept)
	accountsBefore := mustRead(t, store).Accounts

	code, stdout, stderr := runCLI("forget", "--config-dir", gone)
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	if strings.TrimSpace(stdout) != gone {
		t.Errorf("stdout = %q, want the forgotten directory", stdout)
	}
	if got := deliveryDirs(t, store); !slices.Equal(got, []string{kept}) {
		t.Errorf("deliveries = %v, want only %s", got, kept)
	}
	if after, err := os.ReadFile(keptBadge); err != nil || string(after) != `{"claudeAiOauth":{"accessToken":"x"}}` {
		t.Error("forget touched another directory's badge")
	}
	if got := mustRead(t, store).Accounts; !slices.EqualFunc(got, accountsBefore, sameAccount) {
		t.Error("forget changed an account: it must never renew")
	}
}

func TestForgetCommandMatchesTheCleanedPath(t *testing.T) {
	root := t.TempDir()
	store := forgetFixture(t, filepath.Join(root, "a", "b"))

	code, _, stderr := runCLI("forget", "--config-dir", filepath.Join(root, "a", ".", "b")+"/")
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	if got := deliveryDirs(t, store); len(got) != 0 {
		t.Errorf("deliveries = %v, want none", got)
	}
}

func TestForgetCommandUnknownDirectoryExitsTwo(t *testing.T) {
	root := t.TempDir()
	kept := filepath.Join(root, "jail", "claude")
	store := forgetFixture(t, kept)

	code, stdout, stderr := runCLI("forget", "--config-dir", filepath.Join(root, "never-delivered"))
	if code != exitNothing {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitNothing, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	if got := deliveryDirs(t, store); !slices.Equal(got, []string{kept}) {
		t.Errorf("deliveries = %v, want %s untouched", got, kept)
	}
}

func TestForgetCommandNeedsConfigDir(t *testing.T) {
	seededVault(t)

	code, _, stderr := runCLI("forget")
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

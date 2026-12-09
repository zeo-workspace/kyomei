package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// What the first real member hit on 2026-12-09: the folder held a login of
// their own, and the refusal said "log it out" -- the one thing that throws
// that login away. It now names the command that keeps it.
func TestPullIntoAFolderWithItsOwnLoginSaysHowToKeepIt(t *testing.T) {
	root := t.TempDir()
	store := useVault(t, filepath.Join(root, "coordinator"))
	t.Setenv("KYOMEI_MEMBER", filepath.Join(root, "member", "member.json"))
	_ = store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: cliOAuth("a")})

		return nil
	})
	server := &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: store, Renewal: &refresh.Renewal{Store: store, Renewer: refuseRenewal{}, Now: time.Now}},
		Now:     time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
	_, _ = server.TakeRole(context.Background())
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	_, stdout, _ := runCLI("join", ts.URL, "--name", "ana")
	runCLI("team", "approve", strings.TrimSpace(stdout), "--accounts", "1")

	writeOwnLogin := func(dir string) []byte {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]json.RawMessage{"claudeAiOauth": cliOAuth("own")})
		if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}

		return raw
	}

	// A project's folder: import takes it.
	jail := filepath.Join(root, "jail")
	before := writeOwnLogin(jail)
	code, _, stderr := runCLI("pull", "--config-dir", jail)
	if code != exitError {
		t.Errorf("pull over an own login exit %d, want 1", code)
	}
	if want := "kyomei import --config-dir " + jail; !strings.Contains(stderr, want) {
		t.Errorf("the refusal does not name the import:\n%s\nwant %q in it", stderr, want)
	}
	if strings.Contains(stderr, "log it out") {
		t.Errorf("the refusal still suggests logging out:\n%s", stderr)
	}
	if after, _ := os.ReadFile(filepath.Join(jail, ".credentials.json")); string(after) != string(before) {
		t.Error("the folder's own login was touched")
	}

	// The three commands the refusal names do what it says: the login ends in
	// the member's vault and the folder holds the team's badge.
	for _, step := range [][]string{{"import", "--config-dir", jail}, {"forget", "--config-dir", jail}, {"pull", "--config-dir", jail}} {
		if code, _, stderr := runCLI(step...); code != exitActed {
			t.Fatalf("%v exit %d: %s", step, code, stderr)
		}
	}
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, account := range state.Accounts {
		kept = kept || strings.Contains(string(account.OAuth), cliToken("sk-ant-ort01-", "own"))
	}
	if !kept {
		t.Error("the folder's own refresh token is not in the vault after the import")
	}
	if after, _ := os.ReadFile(filepath.Join(jail, ".credentials.json")); strings.Contains(string(after), "refreshToken") ||
		!strings.Contains(string(after), cliToken("sk-ant-oat01-", "a")) {
		t.Errorf("after the three steps the folder does not hold the team's badge: %s", after)
	}

	// The host's own Claude Code: import refuses it, so the hint must not
	// send the member into a second refusal.
	host := filepath.Join(os.Getenv("HOME"), ".claude")
	writeOwnLogin(host)
	code, _, stderr = runCLI("pull")
	if code != exitError {
		t.Errorf("pull over the host's own login exit %d, want 1", code)
	}
	if strings.Contains(stderr, "kyomei import") {
		t.Errorf("the host refusal suggests an import that kyomei refuses:\n%s", stderr)
	}
	if !strings.Contains(stderr, "--config-dir") || !strings.Contains(stderr, host) {
		t.Errorf("the host refusal does not name the folder and another --config-dir:\n%s", stderr)
	}
}

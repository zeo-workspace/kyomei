package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

	ownTokenIn := func(dir, fill string) bool {
		t.Helper()
		raw, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))

		return strings.Contains(string(raw), cliToken("sk-ant-ort01-", fill))
	}
	inVault := func(fill string) bool {
		t.Helper()
		state, err := store.Read()
		if err != nil {
			t.Fatal(err)
		}
		for _, account := range state.Accounts {
			if strings.Contains(string(account.OAuth), cliToken("sk-ant-ort01-", fill)) {
				return true
			}
		}

		return false
	}

	// A project's folder, then the host's own Claude Code: the same refusal,
	// the same one command to keep the login, and it does what it says.
	jail := filepath.Join(root, "jail")
	host := filepath.Join(os.Getenv("HOME"), ".claude")
	for _, c := range []struct {
		name, dir, fill string
		pull            []string
	}{
		{"a project's folder", jail, "own", []string{"pull", "--config-dir", jail}},
		{"the host's own Claude Code", host, "hst", []string{"pull"}},
	} {
		if err := os.MkdirAll(c.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]json.RawMessage{"claudeAiOauth": cliOAuth(c.fill)})
		if err := os.WriteFile(filepath.Join(c.dir, ".credentials.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}

		code, _, stderr := runCLI(c.pull...)
		if code != exitError {
			t.Errorf("%s: pull over an own login exit %d, want 1", c.name, code)
		}
		if !strings.Contains(stderr, "--import-own") || !strings.Contains(stderr, c.dir) {
			t.Errorf("%s: the refusal does not name the folder and --import-own:\n%s", c.name, stderr)
		}
		if strings.Contains(stderr, "log it out") {
			t.Errorf("%s: the refusal still suggests logging out:\n%s", c.name, stderr)
		}
		if !ownTokenIn(c.dir, c.fill) || inVault(c.fill) {
			t.Fatalf("%s: a refused pull changed something", c.name)
		}

		code, _, stderr = runCLI(append(slices.Clone(c.pull), "--import-own")...)
		if code != exitActed {
			t.Fatalf("%s: pull --import-own exit %d: %s", c.name, code, stderr)
		}
		if !inVault(c.fill) {
			t.Errorf("%s: the folder's own refresh token is not in the vault after --import-own", c.name)
		}
		after, _ := os.ReadFile(filepath.Join(c.dir, ".credentials.json"))
		if strings.Contains(string(after), "refreshToken") || !strings.Contains(string(after), cliToken("sk-ant-oat01-", "a")) {
			t.Errorf("%s: the folder does not hold the team's badge: %s", c.name, after)
		}
		if !strings.Contains(stderr, "your own keyring") {
			t.Errorf("%s: nothing said where the login went: %s", c.name, stderr)
		}
	}
}

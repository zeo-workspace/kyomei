package main

// `bind --own-login` and `remove` take kyomei's badge out of the folder, and
// touch nothing else in it.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

var (
	badgeA = cliToken("sk-ant-oat01-", "a")
	badgeB = cliToken("sk-ant-oat01-", "b")
)

// project is a folder in use: an MCP login and settings beside the login.
func (h *cliHost) project(t *testing.T, name string, login json.RawMessage) string {
	t.Helper()
	dir := h.jail(t, name)
	creds := map[string]any{"mcpOAuth": map[string]any{"figma": "kept"}}
	settings := map[string]any{"hasCompletedOnboarding": true}
	if login != nil {
		creds["claudeAiOauth"] = login
		settings["oauthAccount"] = map[string]any{"emailAddress": "x@example.invalid"}
	}
	writeCLIFile(t, filepath.Join(dir, ".credentials.json"), creds)
	writeCLIFile(t, filepath.Join(dir, ".claude.json"), settings)

	return dir
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	code, _, stderr := runCLIWith(context.Background(), args...)
	if code != exitActed {
		t.Fatalf("%v: exit %d: %s", args, code, stderr)
	}

	return stderr
}

// wantLoggedOut checks that only the login and its identity left dir.
func wantLoggedOut(t *testing.T, dir string) {
	t.Helper()
	for file, want := range map[string][2]string{
		".credentials.json": {"claudeAiOauth", "mcpOAuth"},
		".claude.json":      {"oauthAccount", "hasCompletedOnboarding"},
	} {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), want[0]) {
			t.Errorf("%s/%s still has %s", dir, file, want[0])
		}
		if !strings.Contains(string(raw), want[1]) {
			t.Errorf("%s/%s lost %s", dir, file, want[1])
		}
	}
}

func TestOwnLoginTakesTheBadgeOut(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir, other := h.project(t, "web", nil), h.project(t, "api", nil)
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "deliver", "1", "--config-dir", other)
	if !holds(dir, badgeA) {
		t.Fatal("setup: the badge was not delivered")
	}

	mustRun(t, "bind", "--config-dir", dir, "--own-login")
	wantLoggedOut(t, dir)
	if !holds(other, badgeA) {
		t.Error("another folder of the account lost its badge")
	}
	if _, _, stderr := runCLIWith(context.Background(), "redeliver"); holds(dir, badgeA) {
		t.Errorf("redeliver wrote the badge back: %s", stderr)
	}
}

func TestOwnLoginKeepsALoginThatIsNotKyomeis(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	full := h.project(t, "full", cliOAuth("a"))
	h.recordDeliveries(t, full)
	unknown := h.project(t, "unknown", cliBadge(cliToken("sk-ant-oat01-", "u")))

	mustRun(t, "bind", "--config-dir", full, "--own-login")
	mustRun(t, "bind", "--config-dir", unknown, "--own-login")
	if !holds(full, cliToken("sk-ant-ort01-", "a")) {
		t.Error("a login made in the folder was removed")
	}
	if !holds(unknown, cliToken("sk-ant-oat01-", "u")) {
		t.Error("a login kyomei does not know was removed")
	}
}

func TestOwnLoginTakesATeamBadgeOut(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.project(t, "web", cliBadge(cliToken("sk-ant-oat01-", "z")))
	h.seedTeam(t, map[string]int{dir: 4}, teamAccount{Number: 4, Email: "d@example.invalid", ExpiresAt: time.Now().Add(time.Hour)})

	mustRun(t, "bind", "--config-dir", dir, "--own-login")
	wantLoggedOut(t, dir)
}

// A file kyomei will not write is an error with a way out, and the next try
// works although the folder is on no list any more.
func TestOwnLoginSaysWhenTheBadgeStayed(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.project(t, "web", nil)
	mustRun(t, "deliver", "1", "--config-dir", dir)
	creds := filepath.Join(dir, ".credentials.json")
	if err := os.Rename(creds, creds+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(creds+".real", creds); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runCLIWith(context.Background(), "bind", "--config-dir", dir, "--own-login")
	if code != exitError || !strings.Contains(stderr, dir) || !strings.Contains(stderr, "still holds its badge") {
		t.Errorf("exit %d, stderr %q; want 1 naming the folder", code, stderr)
	}
	if err := os.Rename(creds+".real", creds); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "bind", "--config-dir", dir, "--own-login")
	wantLoggedOut(t, dir)
}

func TestRemoveTakesTheBadgeOutOfItsFoldersOnly(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(badgeA), cliIdentity("acct-a", "a@example.invalid"))
	one, two, kept := h.project(t, "one", nil), h.project(t, "two", nil), h.project(t, "kept", nil)
	mustRun(t, "deliver", "1", "--config-dir", one)
	mustRun(t, "deliver", "1", "--config-dir", two)
	mustRun(t, "deliver", "2", "--config-dir", kept)
	gone := filepath.Join(h.root, "projects", "gone", "claude")
	h.recordDeliveries(t, h.configDir, gone)

	stderr := mustRun(t, "remove", "1")
	wantLoggedOut(t, one)
	wantLoggedOut(t, two)
	if !holds(kept, badgeB) {
		t.Error("a folder of another account lost its badge")
	}
	if !holds(h.configDir, badgeA) || !strings.Contains(stderr, h.configDir) {
		t.Errorf("the host must keep its badge and be named; stderr %q", stderr)
	}
	if _, err := os.Stat(filepath.Dir(gone)); !os.IsNotExist(err) {
		t.Errorf("remove created something for a folder that is gone: %v", err)
	}
}

// One folder that cannot be cleaned neither keeps the account nor stops the
// other folders.
func TestRemoveGoesOnPastAFolderItCannotClean(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	bad, good := h.project(t, "bad", nil), h.project(t, "good", nil)
	mustRun(t, "deliver", "1", "--config-dir", bad)
	mustRun(t, "deliver", "1", "--config-dir", good)
	if err := os.WriteFile(filepath.Join(bad, ".credentials.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runCLIWith(context.Background(), "remove", "1")
	if code != exitError || !strings.Contains(stderr, bad) {
		t.Errorf("exit %d, stderr %q; want 1 naming %s", code, stderr, bad)
	}
	wantLoggedOut(t, good)
	if _, err := mustRead(t, h.store).Resolve("1"); err == nil {
		t.Error("the account stayed in the vault")
	}
}

func TestASetupTokenIsSaidToStayValid(t *testing.T) {
	h := newCLIHost(t, false)
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-l", Email: "l@example.invalid", OAuth: cliBadge(cliToken("sk-ant-oat01-", "l")), LongLived: true})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	dir, other := h.project(t, "web", nil), h.project(t, "api", nil)
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "deliver", "1", "--config-dir", other)

	if stderr := mustRun(t, "bind", "--config-dir", dir, "--own-login"); !strings.Contains(stderr, "revoke") {
		t.Errorf("bind --own-login does not say to revoke it: %q", stderr)
	}
	if stderr := mustRun(t, "remove", "1"); !strings.Contains(stderr, "revoke") {
		t.Errorf("remove does not say to revoke it: %q", stderr)
	}
	wantLoggedOut(t, dir)
	wantLoggedOut(t, other)
}

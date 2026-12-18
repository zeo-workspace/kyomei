package main

// `kyomei restore --host REF` (hub docs/SPIKE-6.79-6.82.md, §6.79): the host's
// Claude Code gets REF's full login back -- refresh token included -- and the
// vault stops renewing REF, because a refresh token is single-use and two
// holders log each other out. Every test runs in newCLIHost's sandbox: HOME,
// XDG_*, CLAUDE_CONFIG_DIR and the vault all point into t.TempDir().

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

// restoreHostSandbox is the spike's sequence: the host holds its own full
// login X, `switch 1` adopts it as slot 3 and leaves account 1's badge.
func restoreHostSandbox(t *testing.T) *cliHost {
	t.Helper()
	h := newCLIHost(t, false)
	t.Setenv("XDG_STATE_HOME", filepath.Join(h.root, "xdg-state"))
	h.seedTwo(t)
	h.writeHost(t, cliOAuth("x"), cliIdentity("acct-x", "x@example.invalid"))
	if code, _, stderr := runCLIWith(context.Background(), "switch", "1"); code != exitActed {
		t.Fatalf("switch exit %d: %s", code, stderr)
	}
	if access, hasRefresh := h.hostAccessToken(t); access != cliToken("sk-ant-oat01-", "a") || hasRefresh {
		t.Fatal("the sandbox host does not hold account 1's badge after the switch")
	}

	return h
}

func (h *cliHost) hostRefreshToken(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(h.credsPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OAuth struct {
			RefreshToken string `json:"refreshToken"`
		} `json:"claudeAiOauth"`
		MCP map[string]any `json:"mcpOAuth"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.MCP) == 0 {
		t.Error("mcpOAuth was dropped from .credentials.json (I-1)")
	}

	return doc.OAuth.RefreshToken
}

func (h *cliHost) account(t *testing.T, ref string) vault.Account {
	t.Helper()
	state, err := h.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	acct, err := state.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}

	return *acct
}

func requireNoToken(t *testing.T, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		if strings.Contains(out, "sk-ant-") {
			t.Fatal("a token reached stdout or stderr")
		}
	}
}

func TestRestoreHostGivesTheFullLoginBack(t *testing.T) {
	h := restoreHostSandbox(t)

	code, stdout, stderr := runCLIWith(context.Background(), "restore", "--host", "3", "--json")
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	requireNoToken(t, stdout, stderr)
	var view struct {
		SchemaVersion   int      `json:"schemaVersion"`
		Account         int      `json:"account"`
		ConfigDir       string   `json:"configDir"`
		Backup          string   `json:"backup"`
		AlreadyRestored bool     `json:"alreadyRestored"`
		Undelivered     []string `json:"undelivered"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("--json: %v", err)
	}
	if view.SchemaVersion != 1 || view.Account != 3 || view.ConfigDir != h.configDir || view.AlreadyRestored {
		t.Errorf("--json = %+v", view)
	}

	if got := h.hostRefreshToken(t); got != cliToken("sk-ant-ort01-", "x") {
		t.Error("the host does not hold X's refresh token")
	}
	if access, _ := h.hostAccessToken(t); access != cliToken("sk-ant-oat01-", "x") {
		t.Error("the host does not hold X's access token")
	}
	if got := identityEmail(t, h.globalConfig); got != "x@example.invalid" {
		t.Errorf("~/.claude.json identity = %q, want x@example.invalid", got)
	}

	// The vault stops renewing it: the refresh token now has one holder.
	if acct := h.account(t, "3"); acct.ExportedAt == nil {
		t.Error("slot 3 still renews here; the host and the vault would share one refresh token")
	}
	for _, dir := range h.deliveryDirs(t) {
		if dir == h.configDir {
			t.Error("the host is still on the redelivery list: the timer would write a badge over the restored login")
		}
	}

	// What was overwritten is kept: account 1's badge and the identity.
	if view.Backup == "" {
		t.Fatal("no backup directory reported")
	}
	saved, err := os.ReadFile(filepath.Join(view.Backup, ".credentials.json"))
	if err != nil {
		t.Fatalf("the overwritten credentials were not backed up: %v", err)
	}
	if !strings.Contains(string(saved), cliToken("sk-ant-oat01-", "a")) {
		t.Error("the backup does not hold what the host held before")
	}
	info, err := os.Stat(filepath.Join(view.Backup, ".credentials.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("backup mode = %v, want 0600", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(view.Backup, ".claude.json")); err != nil {
		t.Errorf("the overwritten global config was not backed up: %v", err)
	}
	if !strings.HasPrefix(view.Backup, filepath.Join(h.root, "xdg-state", "kyomei")) {
		t.Errorf("backup %s is not under kyomei's state directory", view.Backup)
	}
}

func TestRestoreHostTwiceExitsTwoAndWritesNothing(t *testing.T) {
	h := restoreHostSandbox(t)
	if code, _, stderr := runCLIWith(context.Background(), "restore", "--host", "3"); code != exitActed {
		t.Fatalf("first restore exit %d: %s", code, stderr)
	}
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, stdout, stderr := runCLIWith(context.Background(), "restore", "--host", "3", "--json")
	if code != exitNothing {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitNothing, stderr)
	}
	if !strings.Contains(stdout, `"alreadyRestored": true`) {
		t.Errorf("--json does not say alreadyRestored: %s", stdout)
	}
	cliRequireUnchanged(t, "second restore", snap)
}

// A `claude /login` after kyomei took the host is a newer login kyomei did not
// write: restoring would destroy it.
func TestRestoreHostRefusesALoginTheHostGotElsewhere(t *testing.T) {
	h := restoreHostSandbox(t)
	h.writeHost(t, cliOAuth("y"), cliIdentity("acct-x", "x@example.invalid"))
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, stdout, stderr := runCLIWith(context.Background(), "restore", "--host", "3")
	if code != exitError {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitError, stderr)
	}
	requireNoToken(t, stdout, stderr)
	if !strings.Contains(stderr, "the host holds a login of its own") || strings.Contains(stderr, "usage:") {
		t.Errorf("the refusal does not explain itself: %s", stderr)
	}
	cliRequireUnchanged(t, "refused restore", snap)
	if h.account(t, "3").ExportedAt != nil {
		t.Error("a refused restore marked the account exported")
	}
}

func TestRestoreHostRefusesABadgeTheVaultDoesNotKnow(t *testing.T) {
	h := restoreHostSandbox(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "z")), cliIdentity("acct-z", "z@example.invalid"))
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.ForgetDelivery(h.configDir)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, _, stderr := runCLIWith(context.Background(), "restore", "--host", "3")
	if code != exitError {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitError, stderr)
	}
	if !strings.Contains(stderr, "does not know") || strings.Contains(stderr, "usage:") {
		t.Errorf("the refusal does not explain itself: %s", stderr)
	}
	cliRequireUnchanged(t, "unknown badge", snap)
}

func TestRestoreHostRefusesWhileAnotherFolderTakesTheAccount(t *testing.T) {
	h := restoreHostSandbox(t)
	other := h.jail(t, "web")
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.RecordDelivery(other, 3)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, _, stderr := runCLIWith(context.Background(), "restore", "--host", "3")
	if code != exitError {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitError, stderr)
	}
	if !strings.Contains(stderr, other) || !strings.Contains(stderr, "--force") {
		t.Errorf("the refusal does not name the folder and the way past it: %s", stderr)
	}
	cliRequireUnchanged(t, "dependent folder", snap)

	code, stdout, stderr := runCLIWith(context.Background(), "restore", "--host", "3", "--force", "--json")
	if code != exitActed {
		t.Fatalf("--force exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, other) {
		t.Errorf("--json does not list the folder that stops being delivered: %s", stdout)
	}
	if h.hostRefreshToken(t) != cliToken("sk-ant-ort01-", "x") {
		t.Error("--force did not restore the login")
	}
}

func TestRestoreHostRefusesAnAccountWithoutARefreshToken(t *testing.T) {
	h := restoreHostSandbox(t)
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-l", Email: "l@example.invalid", OAuth: cliBadge(cliToken("sk-ant-oat01-", "l")), LongLived: true})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, _, stderr := runCLIWith(context.Background(), "restore", "--host", "4")
	if code != exitError {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitError, stderr)
	}
	if !strings.Contains(stderr, "refresh token") {
		t.Errorf("the refusal does not say why: %s", stderr)
	}
	cliRequireUnchanged(t, "no refresh token", snap)
}

func TestRestoreHostNeedsREF(t *testing.T) {
	restoreHostSandbox(t)
	if code, _, _ := runCLIWith(context.Background(), "restore", "--host"); code != exitError {
		t.Errorf("exit %d, want %d", code, exitError)
	}
}

// After a restore, the host holds a login kyomei no longer renews: it is not
// the active account, and a later switch takes the login back into the same
// slot, renewable again.
func TestSwitchAfterRestoreHostTakesTheLoginBackIntoItsSlot(t *testing.T) {
	h := restoreHostSandbox(t)
	if code, _, stderr := runCLIWith(context.Background(), "restore", "--host", "3"); code != exitActed {
		t.Fatalf("restore exit %d: %s", code, stderr)
	}
	if view := listSync(t); view.ActiveAccount != nil {
		t.Errorf("activeAccount = %v after a restore, want null: kyomei does not hold the host's login", *view.ActiveAccount)
	}

	code, stdout, stderr := runCLIWith(context.Background(), "switch", "1", "--json")
	if code != exitActed {
		t.Fatalf("switch exit %d: %s", code, stderr)
	}
	if strings.Contains(stdout, `"adopted": 4`) {
		t.Error("the login came back as a new slot instead of slot 3")
	}
	acct := h.account(t, "3")
	if acct.ExportedAt != nil {
		t.Error("slot 3 is still marked exported after the switch took its login back")
	}
	state, err := h.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Accounts) != 3 {
		t.Errorf("vault holds %d accounts, want 3", len(state.Accounts))
	}
}

func TestRestoreHostLockTimeoutExitsThree(t *testing.T) {
	h := restoreHostSandbox(t)
	if err := os.Mkdir(h.configDir+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	if code, _, _ := runCLIWith(ctx, "restore", "--host", "3"); code != exitBlocked {
		t.Fatalf("exit %d, want %d", code, exitBlocked)
	}
	cliRequireUnchanged(t, "lock timeout", snap)
	if h.account(t, "3").ExportedAt != nil {
		t.Error("a blocked restore marked the account exported")
	}
}

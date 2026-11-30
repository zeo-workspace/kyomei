package main

// Story 003, task 4.1 -- `kyomei switch REF [--json]` (R5.1, R5.2, R5.5, R2.4,
// R3.4 through the CLI).
//
// Exit codes (design.md): 0 switched, 1 error, 2 already active, 3 lock
// timeout. --json prints exactly
// {"schemaVersion":1,"account":N,"adopted":M|null,"alreadyActive":bool}
// on stdout, on exit 0 and on exit 2; diagnostics go to stderr only.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// switchJSON decodes a --json result and insists on exactly the four keys.
func switchJSON(t *testing.T, stdout string) map[string]any {
	t.Helper()
	var view map[string]any
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("stdout is not one JSON object (%d bytes): %v", len(stdout), err)
	}
	keys := make([]string, 0, len(view))
	for k := range view {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"account", "adopted", "alreadyActive", "schemaVersion"}; !slices.Equal(keys, want) {
		t.Errorf("--json keys = %v, want %v", keys, want)
	}

	return view
}

func TestSwitchCommandJSONReportsTheSwitchOnStdoutOnly(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))

	code, stdout, stderr := runCLIWith(context.Background(), "switch", "2", "--json")
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	view := switchJSON(t, stdout)
	if view["schemaVersion"] != float64(1) || view["account"] != float64(2) || view["adopted"] != nil || view["alreadyActive"] != false {
		t.Errorf("--json = %v, want schemaVersion 1, account 2, adopted null, alreadyActive false", view)
	}
	if strings.Contains(stdout, "sk-ant-") || strings.Contains(stderr, "sk-ant-") {
		t.Error("a token reached stdout or stderr")
	}
	access, hasRefresh := h.hostAccessToken(t)
	if access != cliToken("sk-ant-oat01-", "b") || hasRefresh {
		t.Error("the host does not hold account 2's badge")
	}
	if got := identityEmail(t, h.globalConfig); got != "b@example.invalid" {
		t.Errorf("~/.claude.json identity = %q, want b@example.invalid", got)
	}
}

func TestSwitchCommandReportsTheAdoptedHostLogin(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliOAuth("x"), cliIdentity("acct-x", "x@example.invalid"))

	code, stdout, stderr := runCLIWith(context.Background(), "switch", "home", "--json")
	if code != exitActed {
		t.Fatalf("exit %d; stderr: %s", code, stderr)
	}
	view := switchJSON(t, stdout)
	if view["account"] != float64(2) || view["adopted"] != float64(3) {
		t.Errorf("--json = %v, want account 2 and adopted 3", view)
	}
	state, err := h.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := state.Resolve("3"); err != nil || got.AccountUUID != "acct-x" {
		t.Error("the host's own login is not slot 3 in the vault")
	}
}

// R5.2: exit 2, nothing written, and the same object with alreadyActive true.
func TestSwitchCommandAlreadyActiveExitsTwo(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "b")), cliIdentity("acct-b", "b@example.invalid"))
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, stdout, stderr := runCLIWith(context.Background(), "switch", "2", "--json")
	if code != exitNothing {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitNothing, stderr)
	}
	view := switchJSON(t, stdout)
	if view["account"] != float64(2) || view["alreadyActive"] != true {
		t.Errorf("--json = %v, want account 2 and alreadyActive true", view)
	}
	cliRequireUnchanged(t, "already active", snap)
}

// R2.4: a held lock is exit 3 -- never folded into 1 or 2 -- and nothing is
// written. The deadline arrives through the context.
func TestSwitchCommandLockTimeoutExitsThree(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	// Claude Code holds lock 2, <config dir>.lock, and keeps it.
	if err := os.Mkdir(h.configDir+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	code, stdout, _ := runCLIWith(ctx, "switch", "2", "--json")
	if code != exitBlocked {
		t.Fatalf("exit %d, want %d (lock timeout)", code, exitBlocked)
	}
	if stdout != "" {
		t.Errorf("stdout carries %d bytes on a lock timeout; diagnostics belong on stderr", len(stdout))
	}
	cliRequireUnchanged(t, "after a lock timeout", snap)
}

// R3.4 through the CLI: an unknown host badge is exit 1, nothing written, the
// message on stderr, no token anywhere.
func TestSwitchCommandRefusesAnUnknownHostBadge(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	stranger := cliToken("sk-ant-oat01-", "w")
	h.writeHost(t, cliBadge(stranger), cliIdentity("acct-unknown-9", "intruder@example.invalid"))
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	code, stdout, stderr := runCLIWith(context.Background(), "switch", "2", "--json")
	if code != exitError {
		t.Fatalf("exit %d, want %d", code, exitError)
	}
	if stdout != "" {
		t.Errorf("stdout carries %d bytes on an error", len(stdout))
	}
	if stderr == "" {
		t.Error("the refusal printed nothing on stderr")
	}
	if strings.Contains(stderr, stranger) || strings.Contains(stderr, "intruder@") {
		t.Error("stderr carries the unknown badge's token or e-mail local part")
	}
	cliRequireUnchanged(t, "after refusing an unknown badge", snap)
}

// R5.5: errors are exit 1 with nothing on stdout.
func TestSwitchCommandErrorsLeaveStdoutEmpty(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

	for _, args := range [][]string{
		{"switch", "nobody@example.invalid", "--json"},
		{"switch", "--json"},
		{"switch"},
	} {
		code, stdout, stderr := runCLIWith(context.Background(), args...)
		if code != exitError {
			t.Errorf("%v: exit %d, want %d", args, code, exitError)
		}
		if stdout != "" {
			t.Errorf("%v: stdout carries %d bytes on an error", args, len(stdout))
		}
		if stderr == "" {
			t.Errorf("%v: nothing on stderr", args)
		}
	}
	cliRequireUnchanged(t, "after refused command lines", snap)
}

// R1.2 through the CLI: with CLAUDE_CONFIG_DIR set, both files live inside it,
// and the home's own ~/.claude.json -- present and tempting -- is untouched.
func TestSwitchCommandFollowsCLAUDE_CONFIG_DIR(t *testing.T) {
	h := newCLIHost(t, true)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	homeGlobal := filepath.Join(h.home, ".claude.json")
	writeCLIFile(t, homeGlobal, map[string]any{"oauthAccount": json.RawMessage(cliIdentity("acct-a", "a@example.invalid"))})
	snap := cliSnapshot(t, homeGlobal, filepath.Join(h.home, ".claude", ".credentials.json"))

	code, _, stderr := runCLIWith(context.Background(), "switch", "2")
	if code != exitActed {
		t.Fatalf("exit %d; stderr: %s", code, stderr)
	}
	if access, _ := h.hostAccessToken(t); access != cliToken("sk-ant-oat01-", "b") {
		t.Error("the CLAUDE_CONFIG_DIR credentials do not hold account 2's badge")
	}
	if got := identityEmail(t, h.globalConfig); got != "b@example.invalid" {
		t.Errorf("<CLAUDE_CONFIG_DIR>/.claude.json identity = %q, want b@example.invalid", got)
	}
	cliRequireUnchanged(t, "home files while CLAUDE_CONFIG_DIR is set", snap)
}

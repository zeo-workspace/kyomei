package kyomei_test

// Story 003, task 5.1 -- fakeClaudeSession, the emulated Claude Code writer
// (R8.2).
//
// Contract under test (authored with this file; design.md "Harness"):
//
//	func startFakeClaudeSession(t *testing.T, dir string) *fakeClaudeSession
//	    Starts a SEPARATE PROCESS (the test binary re-executed) over the
//	    CLAUDE_CONFIG_DIR-shaped config directory dir. It loops for as long as
//	    it lives: take locks 1 -> 2 (release 1 and retry on contention of 2)
//	    -> 3 with mkdir, renew ONE authorized mcpOAuth entry key-wise through
//	    temp+rename, release in reverse. Uncontended, it completes a renewal
//	    well within a few seconds. It is killed on test cleanup.
//	func (s *fakeClaudeSession) Stop() (fakeClaudeSessionReport, error)
//	    Stops the child, waits for it, and totals what it reported.
//	type fakeClaudeSessionReport struct{ Renewals, UnparseableReads int }
//
// The lock paths below are the three of a CLAUDE_CONFIG_DIR, written out
// literally from briefing 13 §5.1.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

func liveSessionLocks(dir string) []string {
	return []string{
		filepath.Join(dir, ".oauth_refresh.lock"),
		dir + ".lock",
		filepath.Join(dir, ".claude.json.lock"),
	}
}

func liveSessionRead(t *testing.T, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, invarianceCredentialPath))
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

// liveSessionMCPChanged answers whether raw parses and its mcpOAuth differs
// from before's -- what a completed renewal looks like from outside.
func liveSessionMCPChanged(before, raw []byte) bool {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(raw, &b) != nil {
		return false
	}
	doc, err := credential.Parse(raw)
	if err != nil || doc == nil {
		return false
	}

	return string(a["mcpOAuth"]) != string(b["mcpOAuth"])
}

func liveSessionAwaitRenewal(t *testing.T, dir string, before []byte, within time.Duration) bool {
	t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		raw, err := os.ReadFile(filepath.Join(dir, invarianceCredentialPath))
		if err == nil && liveSessionMCPChanged(before, raw) {
			return true
		}
	}

	return false
}

func TestFakeClaudeSessionRenewsOneAuthorizedEntryAndNothingElse(t *testing.T) {
	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	before := liveSessionRead(t, dir)

	session := startFakeClaudeSession(t, dir)
	renewed := liveSessionAwaitRenewal(t, dir, before, 10*time.Second)
	report, err := session.Stop()
	if err != nil {
		t.Fatalf("stopping the writer: %v", err)
	}

	if !renewed {
		t.Error("the writer did not renew an mcpOAuth entry within 10 s")
	}
	if report.Renewals < 1 {
		t.Errorf("the writer reported %d renewals, want at least 1", report.Renewals)
	}
	if report.UnparseableReads != 0 {
		t.Errorf("the writer read %d unparseable files from a sandbox nobody else wrote", report.UnparseableReads)
	}

	after := liveSessionRead(t, dir)
	// Everything but mcpOAuth is the writer's to leave alone: same keys, same
	// values, the account block above all. (credential.Compare is not the
	// judge here: its CR-1 expects a switch, and the writer switches nothing.)
	beforeDoc := invarianceParseDocument(t, "the file before the writer", before)
	afterDoc := invarianceParseDocument(t, "the file after the writer", after)
	if len(afterDoc) != len(beforeDoc) {
		t.Errorf("top-level keys: %v before, %v after", beforeDoc.Keys(), afterDoc.Keys())
	}
	for _, key := range beforeDoc.Keys() {
		if key == "mcpOAuth" {
			continue
		}
		if !invarianceEqualJSON(t, key, beforeDoc[key], afterDoc[key]) {
			t.Errorf("the writer changed top-level key %q; it renews one mcpOAuth entry and nothing else", key)
		}
	}

	keys, servers := invarianceServers(t, "before", before)
	authorized, unauthorized := invarianceSplitServers(t, "before", keys, servers)
	_, afterServers := invarianceServers(t, "after", after)
	for _, key := range unauthorized {
		if !invarianceEqualJSON(t, "mcpOAuth["+key+"]", servers[key], afterServers[key]) {
			t.Errorf("the registered-but-unauthorized entry %q was rewritten; it must stay byte-identical", key)
		}
	}
	changed := 0
	for _, key := range authorized {
		if !invarianceEqualJSON(t, "mcpOAuth["+key+"]", servers[key], afterServers[key]) {
			changed++
		}
	}
	if changed == 0 {
		t.Error("no authorized mcpOAuth entry changed")
	}
}

// The writer follows Claude Code's lock protocol: while another process holds
// lock 2 it writes nothing, and it lets go of lock 1 instead of holding it
// across the wait (briefing 13 §5.1, CKi).
func TestFakeClaudeSessionWaitsForTheLocksAndReleasesLockOneOnContention(t *testing.T) {
	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	locks := liveSessionLocks(dir)
	if err := os.Mkdir(locks[1], 0o700); err != nil {
		t.Fatal(err)
	}
	before := liveSessionRead(t, dir)

	session := startFakeClaudeSession(t, dir)

	sawLockOne, sawLockOneReleased, wroteWhileHeld := false, false, false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		_, err := os.Stat(locks[0])
		switch {
		case err == nil:
			sawLockOne = true
		case sawLockOne:
			sawLockOneReleased = true
		}
		if raw, err := os.ReadFile(filepath.Join(dir, invarianceCredentialPath)); err == nil && string(raw) != string(before) {
			wroteWhileHeld = true
		}
	}
	if err := os.Remove(locks[1]); err != nil {
		t.Fatal(err)
	}
	renewedAfter := liveSessionAwaitRenewal(t, dir, before, 10*time.Second)
	report, err := session.Stop()
	if err != nil {
		t.Fatalf("stopping the writer: %v", err)
	}

	if wroteWhileHeld {
		t.Error("the writer changed the credential file while another process held lock 2")
	}
	if !sawLockOne {
		t.Error("the writer never took lock 1 while lock 2 was contended")
	}
	if !sawLockOneReleased {
		t.Error("the writer held lock 1 for the whole wait on lock 2: that is the deadlock CKi avoids")
	}
	if !renewedAfter || report.Renewals < 1 {
		t.Errorf("the writer did not renew once lock 2 was free (seen: %v, reported: %d)", renewedAfter, report.Renewals)
	}
}

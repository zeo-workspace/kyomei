package kyomei_test

// Story 003, task 5.2 -- the live-session mode runs the hundred switches
// (R8.1, R8.3, R8.4, R8.5).
//
// Contract under test (authored with this file; design.md "Harness"):
//
//	func newSwitcherAdapter(t *testing.T, dir string, targets []json.RawMessage) *switcherAdapter
//	    A credential.Switcher over the config dir dir. Its sandbox vault holds
//	    one account per target (OAuth and identity); a target is mapped to its
//	    account by access token. Each Switch takes the dir's three locks with
//	    a 2 s Wait, runs the production switchLocked, and releases them.
//	func (r fakeClaudeSessionReport) Verdict() error
//	    nil only with at least one renewal and no unparseable read.
//	func invarianceRunLiveSession(t *testing.T, dir string, sw credential.Switcher,
//	    opts invarianceOptions) (fakeClaudeSessionReport, error)
//	    invarianceRun in the live-session mode with a fakeClaudeSession alive
//	    over dir for the whole run; returns the writer's report and the run's
//	    error. Any harness write to the live file in this mode (establishing
//	    it, the sanctioned renewal) must not let the writer read a torn file.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
)

// liveSessionBadgeTargets are the harness's two accounts as badges: the
// production switch writes a badge, and CR-1 compares the written block with
// the target canonically (GOTCHA CR-1).
func liveSessionBadgeTargets(t *testing.T) []json.RawMessage {
	t.Helper()
	accounts := invarianceRequireAccounts(t)
	targets := make([]json.RawMessage, 0, len(accounts))
	for i, full := range accounts {
		badge, err := credential.Badge(full)
		if err != nil {
			t.Fatalf("account %d: %v", i, err)
		}
		targets = append(targets, badge)
	}

	return targets
}

// R8.1, and its hostile half: lifting the live-session refusal must not lift
// the refusal of a mode nobody declared.
func TestInvarianceLiveSessionModeIsNoLongerRefused(t *testing.T) {
	if err := invarianceModeRefusal(invarianceUndeclaredMode); err == nil {
		t.Error("an undeclared mode is no longer refused")
	}
	if err := invarianceModeRefusal(invarianceLiveSession); err != nil {
		t.Errorf("the live-session mode is still refused: %v", err)
	}
}

// R8.3: the run fails unless the writer renewed at least once and never read
// an unparseable file. Hostile rows first.
func TestInvarianceLiveSessionVerdictRequiresARenewalAndNoTornRead(t *testing.T) {
	for _, tc := range []struct {
		report fakeClaudeSessionReport
		ok     bool
	}{
		{fakeClaudeSessionReport{Renewals: 0, UnparseableReads: 0}, false},
		{fakeClaudeSessionReport{Renewals: 5, UnparseableReads: 1}, false},
		{fakeClaudeSessionReport{Renewals: 0, UnparseableReads: 3}, false},
		{fakeClaudeSessionReport{Renewals: 1, UnparseableReads: 0}, true},
		{fakeClaudeSessionReport{Renewals: 40, UnparseableReads: 0}, true},
	} {
		err := tc.report.Verdict()
		if tc.ok && err != nil {
			t.Errorf("%+v: Verdict = %v, want healthy", tc.report, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%+v: Verdict = nil, want a failure", tc.report)
		}
	}
}

// R8.5, hostile half: an adapter that did not take the three locks would write
// straight past a live session. With lock 3 held by another process, the
// adapter must time out and write nothing; once it is free, it must switch.
func TestInvarianceLiveSessionAdapterTakesTheLocks(t *testing.T) {
	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	targets := liveSessionBadgeTargets(t)
	adapter := newSwitcherAdapter(t, dir, targets)
	lockThree := filepath.Join(dir, ".claude.json.lock")
	if err := os.Mkdir(lockThree, 0o700); err != nil {
		t.Fatal(err)
	}
	before := liveSessionRead(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	start := time.Now()
	err := adapter.Switch(ctx, targets[0])
	elapsed := time.Since(start)
	if !errors.Is(err, platform.ErrLockTimeout) {
		t.Errorf("err = %v, want platform.ErrLockTimeout while lock 3 is held", err)
	}
	if elapsed > 8*time.Second {
		t.Errorf("the adapter waited %s on a held lock; its 2 s Wait must fail a deadlock in seconds", elapsed.Round(time.Millisecond))
	}
	if string(liveSessionRead(t, dir)) != string(before) {
		t.Error("the adapter wrote the live file while another process held lock 3")
	}

	if err := os.Remove(lockThree); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Switch(ctx, targets[0]); err != nil {
		t.Fatalf("the adapter failed with the locks free: %v", err)
	}
	doc := invarianceParseDocument(t, "after the adapter's switch", liveSessionRead(t, dir))
	block, _ := doc.Get(invarianceAccountKey)
	if !invarianceEqualJSON(t, "the account block", block, targets[0]) {
		t.Error("the adapter did not write the requested badge")
	}
	for _, l := range liveSessionLocks(dir) {
		if _, err := os.Stat(l); err == nil {
			t.Errorf("lock %s left behind by the adapter", l)
		}
	}
}

// R8.1-R8.5 together: the hundred switches (the -invariance.switches default)
// with the writer alive, every iteration judged by credential.Compare.
func TestInvarianceLiveSessionModeRunsTheHundredSwitches(t *testing.T) {
	dir := invarianceSandbox(t, materialiseMixedName, invarianceSandboxSeed)
	targets := liveSessionBadgeTargets(t)
	adapter := newSwitcherAdapter(t, dir, targets)

	report, err := invarianceRunLiveSession(t, dir, adapter, invarianceOptions{Mode: invarianceLiveSession, Accounts: targets})
	if err != nil {
		t.Fatalf("the live-session run failed: %v", err)
	}
	if verdict := report.Verdict(); verdict != nil {
		t.Errorf("the writer's verdict: %v", verdict)
	}
	if report.Renewals < 1 {
		t.Errorf("the writer completed %d renewals during the run; a writer that never contends proves nothing", report.Renewals)
	}
	if report.UnparseableReads != 0 {
		t.Errorf("the writer read %d unparseable files during the run (I-5)", report.UnparseableReads)
	}
}

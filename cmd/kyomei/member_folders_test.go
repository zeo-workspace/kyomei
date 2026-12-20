package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

// renewOnCoordinator stands in for a renewal of account 1: its access token
// changes, which is what every folder holding its badge must follow.
func (r *memberRig) renewOnCoordinator(t *testing.T, fill string) string {
	t.Helper()
	fresh := cliToken("sk-ant-oat01-", fill)
	if err := r.store.Update(context.Background(), func(st *vault.State) error {
		var oauth map[string]any
		if err := json.Unmarshal(st.Accounts[0].OAuth, &oauth); err != nil {
			return err
		}
		oauth["accessToken"] = fresh
		raw, err := json.Marshal(oauth)
		st.Accounts[0].OAuth = raw

		return err
	}); err != nil {
		t.Fatal(err)
	}

	return fresh
}

func holds(dir, token string) bool {
	raw, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))

	return bytes.Contains(raw, []byte(token))
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	// Generous: a build sandbox runs these several times slower than a desk.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (r *memberRig) folders(t *testing.T) map[string]int {
	t.Helper()
	var state memberState
	raw, _ := os.ReadFile(r.memberFile)
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}

	return state.Folders
}

// One member service, every folder: a renewal on the coordinator reaches each
// registered folder through a single watch.
func TestOneWatchKeepsEveryRegisteredFolderCurrent(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	a, b := filepath.Join(filepath.Dir(r.jail), "a"), filepath.Join(filepath.Dir(r.jail), "b")
	for _, dir := range []string{a, b} {
		if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", dir); code != exitActed {
			t.Fatalf("pull into %s exit %d: %s", dir, code, stderr)
		}
	}
	if got := r.folders(t); len(got) != 2 || got[a] != 1 || got[b] != 1 {
		t.Fatalf("registered folders = %v, want both on account 1", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var journal string
	go func() {
		defer close(done)
		_, _, journal = r.cli(ctx, "pull", "--watch")
	}()
	defer func() {
		cancel()
		<-done
		if t.Failed() {
			t.Logf("the watch's journal:\n%s", journal)
		}
	}()

	fresh := r.renewOnCoordinator(t, "n")
	waitFor(t, "both folders to hold the renewed badge", func() bool { return holds(a, fresh) && holds(b, fresh) })

	// A folder registered while the watch runs is served from the next renewal on.
	c := filepath.Join(filepath.Dir(r.jail), "c")
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", c); code != exitActed {
		t.Fatalf("pull into %s exit %d: %s", c, code, stderr)
	}
	again := r.renewOnCoordinator(t, "m")
	waitFor(t, "the three folders to hold the second renewal", func() bool { return holds(a, again) && holds(b, again) && holds(c, again) })
}

// The member's own timer and the team's watch must never fight over a folder.
func TestTheMembersOwnTimerNeverTouchesATeamFolder(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}
	before, _ := os.ReadFile(filepath.Join(r.jail, ".credentials.json"))
	r.cli(context.Background(), "redeliver")
	r.cli(context.Background(), "tick")
	if after, _ := os.ReadFile(filepath.Join(r.jail, ".credentials.json")); !bytes.Equal(before, after) {
		t.Error("redeliver or tick rewrote a team folder")
	}
	if state, _ := r.store.Read(); len(state.Deliveries) != 0 {
		t.Errorf("a team folder was recorded as a local delivery: %+v", state.Deliveries)
	}
}

// A folder has one owner, and a command typed by hand moves it -- saying so.
// The automatic paths then respect the new owner.
func TestAManualCommandMovesAFolderBetweenTheTeamAndTheMember(t *testing.T) {
	r := newMemberRig(t)
	cacheFile := filepath.Join(t.TempDir(), "quota.json") // the watch leaves its mark beside it
	t.Setenv("KYOMEI_QUOTA", cacheFile)
	r.joinApproved(t)
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}

	// The member chooses one of their own accounts for the folder.
	code, _, stderr := r.cli(context.Background(), "deliver", "1", "--config-dir", r.jail)
	if code != exitActed || !strings.Contains(stderr, "team") {
		t.Fatalf("deliver onto a team folder exit %d, and must say the owner changed: %s", code, stderr)
	}
	if got := r.folders(t); len(got) != 0 {
		t.Fatalf("the folder is still registered with the team after a manual deliver: %v", got)
	}
	ours, _ := os.ReadFile(filepath.Join(r.jail, ".credentials.json"))

	// The watch has nothing registered now; a renewal must leave the folder alone.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	other := filepath.Join(filepath.Dir(r.jail), "other")
	r.cli(context.Background(), "pull", "--config-dir", other)
	done := make(chan struct{})
	go func() { defer close(done); r.cli(ctx, "pull", "--watch") }()
	// The rig's coordinator and member share one vault, so a renewal that lands
	// while the watch's first request is being sealed makes the coordinator
	// rewrite r.jail, rightly, as a local delivery. The first pass goes first.
	alive := filepath.Join(filepath.Dir(cacheFile), "pull-watch.alive")
	waitFor(t, "the watch's first pass", func() bool { _, err := os.Stat(alive); return err == nil })
	fresh := r.renewOnCoordinator(t, "n")
	// The watch is stopped once it has demonstrably served a pass, not after
	// a fixed time a slow machine may not make.
	waitFor(t, "the still-registered folder to follow the renewal", func() bool { return holds(other, fresh) })
	cancel()
	<-done
	if after, _ := os.ReadFile(filepath.Join(r.jail, ".credentials.json")); !bytes.Equal(ours, after) {
		t.Error("the team's watch wrote a folder the member had taken back")
	}

	// And back: a pull by hand makes it a team folder again, and the member's
	// own delivery record goes, so their timer stops writing it.
	code, _, stderr = r.cli(context.Background(), "pull", "--config-dir", r.jail)
	if code != exitActed || !strings.Contains(stderr, "own") {
		t.Fatalf("pull onto a local folder exit %d, and must say the owner changed: %s", code, stderr)
	}
	if state, _ := r.store.Read(); len(state.Deliveries) != 0 {
		t.Errorf("the local delivery outlived the pull: %+v", state.Deliveries)
	}
	if got := r.folders(t); got[r.jail] != 1 {
		t.Errorf("the folder is not registered with the team after the pull: %v", got)
	}
}

func TestForgetDropsATeamFolder(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)
	if code, _, stderr := r.cli(context.Background(), "forget", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("forget exit %d: %s", code, stderr)
	}
	if got := r.folders(t); len(got) != 0 {
		t.Errorf("folders after forget = %v", got)
	}
	if code, _, _ := r.cli(context.Background(), "forget", "--config-dir", r.jail); code != exitNothing {
		t.Errorf("a second forget exit %d, want 2", code)
	}
}

// One listing answers "what can this machine use": its own accounts and the
// team's, told apart, with the slot `deliver` takes.
func TestListShowsTheTeamsAccountsAndDeliverTakesTheirSlot(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)

	_, stdout, _ := r.cli(context.Background(), "list", "--json")
	var view struct {
		Accounts     []map[string]any `json:"accounts"`
		TeamAccounts []struct {
			Slot    string   `json:"slot"`
			Number  int      `json:"number"`
			Source  string   `json:"source"`
			Email   string   `json:"email"`
			Folders []string `json:"folders"`
		} `json:"teamAccounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("list --json = %s (%v)", stdout, err)
	}
	if len(view.TeamAccounts) != 1 || view.TeamAccounts[0].Slot != "t1" || view.TeamAccounts[0].Source != "team" ||
		view.TeamAccounts[0].Email != "a@example.invalid" || len(view.TeamAccounts[0].Folders) != 1 {
		t.Fatalf("teamAccounts = %+v", view.TeamAccounts)
	}
	// The contract Zeo reads today is untouched: the team's accounts are
	// beside `accounts`, not inside it.
	for _, own := range view.Accounts {
		if own["source"] == "team" {
			t.Error("a team account appeared inside `accounts`, which the shipped Zeo reads as local slots")
		}
	}
	if _, stdout, _ = r.cli(context.Background(), "list"); !strings.Contains(stdout, "t1") || !strings.Contains(stdout, "team") {
		t.Errorf("plain list does not show the team's account: %q", stdout)
	}

	// deliver t1 is pull's registration under the name Zeo already calls.
	second := filepath.Join(filepath.Dir(r.jail), "second")
	code, stdout, stderr := r.cli(context.Background(), "deliver", "t1", "--config-dir", second, "--json")
	if code != exitActed {
		t.Fatalf("deliver t1 exit %d: %s", code, stderr)
	}
	var delivered struct {
		Delivered struct {
			Account   int    `json:"account"`
			ConfigDir string `json:"configDir"`
			Source    string `json:"source"`
		} `json:"delivered"`
	}
	if err := json.Unmarshal([]byte(stdout), &delivered); err != nil || delivered.Delivered.Account != 1 || delivered.Delivered.ConfigDir != second || delivered.Delivered.Source != "team" {
		t.Errorf("deliver t1 --json = %s (%v)", stdout, err)
	}
	if got := r.folders(t); got[second] != 1 {
		t.Errorf("deliver t1 did not register the folder: %v", got)
	}
	if !holds(second, cliToken("sk-ant-oat01-", "a")) || holds(second, "refreshToken") {
		t.Error("deliver t1 did not write the team's badge")
	}
}

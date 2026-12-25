package main

// Accounts sync (hub docs/ACCOUNTS-SYNC-PROPOSAL.md): kyomei holds which
// account each folder uses, the active account, and the accounts held out of
// the automatic choices, so a frontend (Zeo) keeps no copy that a CLI change
// could leave pointing at nothing -- the 2026-12-15 report: own 4 removed,
// team t4 kept, and Zeo still asking for 4.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

type syncList struct {
	ActiveAccount *string `json:"activeAccount"`
	Accounts      []struct {
		Number   int  `json:"number"`
		Disabled bool `json:"disabled"`
	} `json:"accounts"`
	TeamAccounts []struct {
		Slot     string `json:"slot"`
		Disabled bool   `json:"disabled"`
	} `json:"teamAccounts"`
	Folders []struct {
		ConfigDir string `json:"configDir"`
		Binding   string `json:"binding"`
		Holds     string `json:"holds"`
	} `json:"folders"`
	OrphanedBindings []struct {
		ConfigDir  string   `json:"configDir"`
		Was        string   `json:"was"`
		Email      string   `json:"email"`
		Candidates []string `json:"candidates"`
	} `json:"orphanedBindings"`
	WatchPaths []string `json:"watchPaths"`
}

func listSync(t *testing.T) syncList {
	t.Helper()
	code, stdout, stderr := runCLIWith(context.Background(), "list", "--json")
	if code != exitActed {
		t.Fatalf("list exit %d: %s", code, stderr)
	}
	var view syncList
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("list --json: %v", err)
	}

	return view
}

// seedTeam writes a member file offering the team's accounts. Listing,
// binding and disabling read it only; nothing here reaches a coordinator.
func (h *cliHost) seedTeam(t *testing.T, folders map[string]int, team ...teamAccount) {
	t.Helper()
	path := filepath.Join(h.root, "xdg-config", "kyomei", "member.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(memberState{URL: "https://coordinator.invalid", MemberID: "m1", Name: "nei", Store: storeFile, Team: team, Folders: folders})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *cliHost) jail(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(h.root, "projects", name, "claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestBindRecordsTheFolderAndListShowsIt(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")

	if code, _, stderr := runCLIWith(context.Background(), "bind", "--config-dir", dir, "home"); code != exitActed {
		t.Fatalf("bind exit %d: %s", code, stderr)
	}
	view := listSync(t)
	i := slices.IndexFunc(view.Folders, func(f struct {
		ConfigDir string `json:"configDir"`
		Binding   string `json:"binding"`
		Holds     string `json:"holds"`
	}) bool {
		return f.ConfigDir == dir
	})
	if i < 0 || view.Folders[i].Binding != "2" {
		t.Fatalf("folders = %+v, want %s bound to 2 (the alias resolved to its slot)", view.Folders, dir)
	}
	if !slices.Contains(view.WatchPaths, filepath.Join(h.root, "xdg-data", "kyomei", "placement.json")) {
		t.Errorf("watchPaths = %v, want the placement file among them", view.WatchPaths)
	}

	// Hostile: an account nobody holds is refused, and nothing is recorded.
	other := h.jail(t, "api")
	if code, _, _ := runCLIWith(context.Background(), "bind", "--config-dir", other, "t9"); code == exitActed {
		t.Fatal("bind to an account kyomei does not hold succeeded")
	}
	if code, _, _ := runCLIWith(context.Background(), "bind", "--config-dir", h.configDir, "1"); code == exitActed {
		t.Fatal("bind of the host's own Claude Code succeeded; that is what switch is for")
	}
}

// The 2026-12-15 case: the own account is removed, the team's account with
// the same e-mail stays. The folder is not moved behind the operator's back;
// it is reported once, with the candidate, and a deliver says how to fix it.
func TestARemovedAccountLeavesAnOrphanWithItsCandidate(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedTeam(t, nil, teamAccount{Number: 4, Email: "b@example.invalid", ExpiresAt: time.Now().Add(time.Hour)})
	dir := h.jail(t, "web")
	if code, _, stderr := runCLIWith(context.Background(), "bind", "--config-dir", dir, "2"); code != exitActed {
		t.Fatalf("bind exit %d: %s", code, stderr)
	}
	if code, _, stderr := runCLIWith(context.Background(), "remove", "2"); code != exitActed {
		t.Fatalf("remove exit %d: %s", code, stderr)
	}

	view := listSync(t)
	if len(view.OrphanedBindings) != 1 {
		t.Fatalf("orphanedBindings = %+v, want one", view.OrphanedBindings)
	}
	o := view.OrphanedBindings[0]
	if o.ConfigDir != dir || o.Was != "2" || o.Email != "b@example.invalid" || !slices.Equal(o.Candidates, []string{"t4"}) {
		t.Errorf("orphan = %+v, want %s was 2 (b@), candidate t4", o, dir)
	}

	code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", dir)
	if code != exitError || !strings.Contains(stderr, "t4") || !strings.Contains(stderr, "kyomei bind") {
		t.Errorf("deliver of an orphan: exit %d, stderr %q; want 1 naming t4 and the bind that fixes it", code, stderr)
	}
}

// A slot reused by another login is not the account the folder was bound to.
func TestASlotHoldingAnotherAccountIsAnOrphan(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	if code, _, stderr := runCLIWith(context.Background(), "bind", "--config-dir", dir, "2"); code != exitActed {
		t.Fatalf("bind exit %d: %s", code, stderr)
	}
	placement := filepath.Join(h.root, "xdg-data", "kyomei", "placement.json")
	raw, err := os.ReadFile(placement)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(placement, []byte(strings.ReplaceAll(string(raw), "acct-b", "acct-someone-else")), 0o600); err != nil {
		t.Fatal(err)
	}
	if view := listSync(t); len(view.OrphanedBindings) != 1 {
		t.Fatalf("orphanedBindings = %+v, want slot 2 reported: it holds another account", view.OrphanedBindings)
	}
}

func TestDisableHoldsAnAccountOutAndEnablePutsItBack(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedTeam(t, nil, teamAccount{Number: 3, Email: "c@example.invalid", ExpiresAt: time.Now().Add(time.Hour)})

	for _, ref := range []string{"1", "t3"} {
		if code, _, stderr := runCLIWith(context.Background(), "disable", ref); code != exitActed {
			t.Fatalf("disable %s exit %d: %s", ref, code, stderr)
		}
	}
	view := listSync(t)
	if !view.Accounts[0].Disabled || view.Accounts[1].Disabled || !view.TeamAccounts[0].Disabled {
		t.Fatalf("disabled flags = %+v / %+v, want 1 and t3", view.Accounts, view.TeamAccounts)
	}
	if code, _, _ := runCLIWith(context.Background(), "disable", "1"); code != exitNothing {
		t.Errorf("disabling a disabled account exit %d, want %d", code, exitNothing)
	}
	if code, _, stderr := runCLIWith(context.Background(), "enable", "1"); code != exitActed {
		t.Fatalf("enable exit %d: %s", code, stderr)
	}
	if view := listSync(t); view.Accounts[0].Disabled {
		t.Error("enable left account 1 disabled")
	}

	// A disabled account is still an explicit choice.
	if code, _, stderr := runCLIWith(context.Background(), "disable", "2"); code != exitActed {
		t.Fatalf("disable 2 exit %d: %s", code, stderr)
	}
	dir := h.jail(t, "web")
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "2", "--config-dir", dir); code != exitActed {
		t.Errorf("an explicit deliver of a disabled account: exit %d, %s", code, stderr)
	}
}

// A disable is each machine's own choice, so the one on the coordinator says
// which members it does not reach, and is silent when it reaches everything.
func TestDisableNamesTheMembersItDoesNotReach(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedTeam(t, nil, teamAccount{Number: 3, Email: "c@example.invalid", ExpiresAt: time.Now().Add(time.Hour)})
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Members = []vault.Member{
			{ID: "m1", Name: "notebook", Accounts: []int{1}},
			{ID: "m2", Name: "desk", Accounts: []int{1}},
			{ID: "m3", Name: "server", Accounts: []int{3}},
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	_, stdout, stderr := runCLIWith(context.Background(), "disable", "1")
	if stdout != "1\tdisabled\n" {
		t.Errorf("stdout = %q, want the line Zeo reads, alone", stdout)
	}
	if !strings.Contains(stderr, "desk, notebook still receive account 1") || strings.Contains(stderr, "server") {
		t.Errorf("stderr = %q, want the two members that receive account 1", stderr)
	}
	// Nobody receives 2; t3 is somebody else's account 3, not this vault's;
	// and an enable takes nothing from anyone.
	for _, args := range [][]string{{"disable", "2"}, {"disable", "t3"}, {"enable", "1"}} {
		if code, _, stderr := runCLIWith(context.Background(), args...); code != exitActed || strings.Contains(stderr, "still receive") {
			t.Errorf("%v: exit %d, %q; want no word about members", args, code, stderr)
		}
	}
}

func TestDeliverWithoutRefFollowsTheActiveAccount(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")

	// No account on the host: nothing to follow.
	code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", dir)
	if code != exitError || !strings.Contains(stderr, "switch") {
		t.Fatalf("deliver with no active account: exit %d, %q; want 1 pointing at switch", code, stderr)
	}

	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "b")), cliIdentity("acct-b", "b@example.invalid"))
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", dir); code != exitActed {
		t.Fatalf("deliver exit %d: %s", code, stderr)
	}
	if !holds(dir, cliToken("sk-ant-oat01-", "b")) {
		t.Error("the folder does not hold the active account 2")
	}
	view := listSync(t)
	if view.ActiveAccount == nil || *view.ActiveAccount != "2" {
		t.Errorf("activeAccount = %v, want 2", view.ActiveAccount)
	}
	for _, f := range view.Folders {
		if f.ConfigDir == dir && (f.Binding != "active" || f.Holds != "2") {
			t.Errorf("folder = %+v, want bound to active, holding 2", f)
		}
	}
}

// A switch moves the active account, and every folder following it.
func TestSwitchRedeliversTheFoldersFollowingTheActiveAccount(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	follower, pinned := h.jail(t, "web"), h.jail(t, "api")
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", follower); code != exitActed {
		t.Fatalf("deliver exit %d: %s", code, stderr)
	}
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "1", "--config-dir", pinned); code != exitActed {
		t.Fatalf("deliver 1 exit %d: %s", code, stderr)
	}

	if code, _, stderr := runCLIWith(context.Background(), "switch", "2"); code != exitActed {
		t.Fatalf("switch exit %d: %s", code, stderr)
	}
	if !holds(follower, cliToken("sk-ant-oat01-", "b")) {
		t.Error("the folder following the active account did not move to 2")
	}
	if !holds(pinned, cliToken("sk-ant-oat01-", "a")) {
		t.Error("the folder bound to 1 by an explicit deliver moved")
	}
}

func TestOwnLoginFolderGetsNothing(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), nil)
	dir := h.jail(t, "web")
	if code, _, stderr := runCLIWith(context.Background(), "bind", "--config-dir", dir, "--own-login"); code != exitActed {
		t.Fatalf("bind --own-login exit %d: %s", code, stderr)
	}
	if code, _, _ := runCLIWith(context.Background(), "deliver", "--config-dir", dir); code != exitNothing {
		t.Errorf("deliver into an own-login folder exit %d, want %d", code, exitNothing)
	}
	if _, err := os.Stat(filepath.Join(dir, ".credentials.json")); err == nil {
		t.Error("kyomei wrote into a folder that keeps its own login")
	}
}

// A member's host on a team account: the active account is its slot.
func TestActiveAccountNamesATeamSlot(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "z")), cliIdentity("", "d@example.invalid"))
	h.seedTeam(t, map[string]int{h.configDir: 4}, teamAccount{Number: 4, Email: "d@example.invalid", ExpiresAt: time.Now().Add(time.Hour)})
	view := listSync(t)
	if view.ActiveAccount == nil || *view.ActiveAccount != "t4" {
		t.Errorf("activeAccount = %v, want t4", view.ActiveAccount)
	}
}

func TestTeamDisabledChecksTheIdentity(t *testing.T) {
	f := &strategy.PlacementFile{}
	f.SetDisabled(strategy.AccountRef{Ref: "t4", Email: "d@example.invalid"}, true)
	f.SetDisabled(strategy.AccountRef{Ref: "t5", Email: "gone@example.invalid"}, true)
	got := teamDisabled(f, []teamAccount{{Number: 4, Email: "d@example.invalid"}, {Number: 5, Email: "e@example.invalid"}})
	if !got[4] || got[5] {
		t.Errorf("teamDisabled = %v, want t4 only (t5 now holds another account)", got)
	}
}

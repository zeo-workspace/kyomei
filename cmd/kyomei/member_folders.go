package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// A folder -- a Claude Code configuration directory -- has exactly one owner:
// whoever keeps rewriting it. A team folder is in memberState.Folders and is
// written by `pull`; a local one is a delivery in the vault and is written by
// `deliver`, `redeliver` and `tick`. Without that rule the two would undo each
// other within minutes (docs/TEAM-MEMBER-PROPOSAL.md §5).
//
// A command typed by hand moves the owner and says so. Nothing automatic
// does: the watch reads only the folder map, the timer only the vault.

// teamAccount is an account the coordinator offered this member, as of the
// last fetch.
type teamAccount struct {
	Number    int       `json:"number"`
	Email     string    `json:"email,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// teamAccountView is a team account in `list --json`, beside the member's own
// accounts and never among them: the contract Zeo reads treats every entry of
// `accounts` as a local slot.
type teamAccountView struct {
	// Slot is what `deliver` takes for it: t4 is the team's account 4.
	Slot      string    `json:"slot"`
	Number    int       `json:"number"`
	Source    string    `json:"source"`
	Email     string    `json:"email,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
	Folders   []string  `json:"folders"`
	// Disabled (0.9.0): this member holds it out of its own automatic swap.
	Disabled bool `json:"disabled"`
	// PlanEndsAt (after 0.12.0) is this member's own date for it (plan-ends).
	PlanEndsAt *time.Time `json:"planEndsAt,omitempty"`
}

// teamSlot reads a team account's slot: "t4" is 4.
func teamSlot(ref string) (int, bool) {
	digits, ok := strings.CutPrefix(ref, "t")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(digits)

	return n, err == nil && n > 0
}

// readMemberFile reads the member file without its secrets. ok is false on a
// machine that joined no coordinator.
func (a *app) readMemberFile() (memberState, bool, error) {
	raw, err := platform.ReadFileIfRegular(a.paths.MemberFile)
	if err != nil || raw == nil {
		return memberState{}, false, err
	}
	var state memberState
	if err := json.Unmarshal(raw, &state); err != nil {
		return memberState{}, false, fmt.Errorf("reading %s: %w", a.paths.MemberFile, err)
	}
	// A 0.7.0 file not migrated yet holds the only copy of the secrets: a
	// save must write them back.
	state.keepInFile = len(state.SignSeed) > 0 && state.Store != storeFile

	return state, true, nil
}

// updateMemberFile applies fn to the member file as it is on disk now, under
// a lock. The watch, a one-shot pull and a deliver all write it; each changes
// its own fields of a fresh read, never a copy it has held for hours.
func (a *app) updateMemberFile(ctx context.Context, fn func(*memberState)) error {
	held, err := platform.DirLock{Path: a.paths.MemberFile + ".lock", Stale: 60 * time.Second}.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()
	state, ok, err := a.readMemberFile()
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s is gone; join again", a.paths.MemberFile)
	}
	fn(&state)

	return a.saveMember(state)
}

// watchedFolders answers what a watch serves: the one folder named, or every
// registered folder as the member file lists them now, or -- on a machine
// that registered none -- the host's own Claude Code, as 0.7.0 did.
func (a *app) watchedFolders(state *memberState, only *platform.ClaudeTarget) ([]platform.ClaudeTarget, error) {
	if only != nil {
		return []platform.ClaudeTarget{*only}, nil
	}
	if onDisk, ok, err := a.readMemberFile(); err != nil {
		return nil, err
	} else if ok {
		state.Folders, state.Mixed = onDisk.Folders, onDisk.Mixed
	}
	if len(state.Folders) == 0 {
		host, err := a.pullTarget("")

		return []platform.ClaudeTarget{host}, err
	}
	dirs := make([]string, 0, len(state.Folders))
	for dir := range state.Folders {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	targets := make([]platform.ClaudeTarget, 0, len(dirs))
	for _, dir := range dirs {
		target, err := a.pullTarget(dir)
		if err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}

	return targets, nil
}

// claimForTeam ends the member's own delivery to dir after a pull typed by
// hand: the folder is the team's now, and the member's timer must stop
// writing it.
func (a *app) claimForTeam(ctx context.Context, dir string) {
	state, err := a.store.Read()
	if err != nil {
		return
	}
	for _, d := range state.Deliveries {
		if d.ConfigDir != dir {
			continue
		}
		if _, ok, err := a.keyring.Forget(ctx, dir); err == nil && ok {
			fmt.Fprintf(a.stderr, "kyomei: %s was delivered from your own keyring (account %d); it takes the team's badge now, and your own redelivery stops writing it\n", dir, d.Account)
		}

		return
	}
}

// releaseFromTeam takes dir out of the folder map and reports whether it was
// there. said is printed when it was: a deliver typed by hand says the owner
// changed, a forget says nothing more than its own answer.
func (a *app) releaseFromTeam(ctx context.Context, dir, said string) bool {
	target, err := a.pullTarget(dir)
	if err != nil {
		return false
	}
	state, ok, err := a.readMemberFile()
	if err != nil || !ok {
		return false
	}
	if _, registered := state.Folders[target.ConfigDir]; !registered {
		return false
	}
	if err := a.updateMemberFile(ctx, func(onDisk *memberState) {
		delete(onDisk.Folders, target.ConfigDir)
		delete(onDisk.Mixed, target.ConfigDir)
	}); err != nil {
		fmt.Fprintln(a.stderr, "kyomei: the folder is still registered with the team:", err)

		return false
	}
	if said != "" {
		fmt.Fprintf(a.stderr, said, target.ConfigDir)
	}

	return true
}

// deliverTeam is `deliver tN --config-dir DIR`: pull's registration under the
// name a surface that already calls `deliver` uses.
func (a *app) deliverTeam(ctx context.Context, number int, dir string, asJSON, importOwn bool) error {
	state, err := a.loadMember(ctx)
	if err != nil {
		return err
	}
	target, err := a.pullTarget(dir)
	if err != nil {
		return err
	}
	client, err := memberClient(state)
	if err != nil {
		return err
	}
	_, view, err := a.pullOnce(ctx, client, &state, strconv.Itoa(number), target, importOwn)
	if err != nil {
		return err
	}
	a.claimForTeam(ctx, target.ConfigDir)
	if asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int `json:"schemaVersion"`
			Delivered     any `json:"delivered"`
		}{schemaVersion, struct {
			Account   int       `json:"account"`
			ConfigDir string    `json:"configDir"`
			ExpiresAt time.Time `json:"expiresAt"`
			Source    string    `json:"source"`
			Slot      string    `json:"slot"`
		}{view.Account, view.ConfigDir, view.ExpiresAt, "team", "t" + strconv.Itoa(view.Account)}})
	}
	fmt.Fprintf(a.stdout, "t%d\t%s\t%s\n", view.Account, view.ConfigDir, view.ExpiresAt.UTC().Format(time.RFC3339))

	return nil
}

// teamAccountViews answers the team's accounts for `list`, from the member
// file: no network call, so a listing never waits on the coordinator.
func (a *app) teamAccountViews() []teamAccountView {
	views := []teamAccountView{}
	state, ok, err := a.readMemberFile()
	if err != nil || !ok {
		return views
	}
	for _, t := range state.Team {
		view := teamAccountView{Slot: "t" + strconv.Itoa(t.Number), Number: t.Number, Source: "team", Email: t.Email, ExpiresAt: t.ExpiresAt, Folders: []string{}}
		for dir, account := range state.Folders {
			if account == t.Number {
				view.Folders = append(view.Folders, dir)
			}
		}
		slices.Sort(view.Folders)
		views = append(views, view)
	}

	return views
}

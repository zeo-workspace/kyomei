package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The stores move-dir rewrites, as named in its output. They are kyomei's own
// records keyed by a Claude Code folder's path (hub docs/SPIKE-6.79-6.82.md,
// Spike B); Zeo's tables and Claude Code's own files are Zeo's to move.
const (
	storeDeliveries  = "deliveries"   // vault: what the timer redelivers
	storeBindings    = "bindings"     // placement.json: which account a folder uses
	storeHolds       = "holds"        // placement.json: folders kept on their account
	storePolicies    = "policies"     // policy.json: the swap policy per folder
	storeTeamFolders = "team-folders" // member.json: folders a watch keeps current
	storeTeamMixed   = "team-mixed"   // member.json: team folders that may take an own account
)

// moveChange is one record that moves.
type moveChange struct {
	Store string `json:"store"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// moveDirView is the versioned --json answer of `move-dir`.
type moveDirView struct {
	SchemaVersion int          `json:"schemaVersion"`
	Old           string       `json:"old"`
	New           string       `json:"new"`
	Applied       bool         `json:"applied"`
	Changes       []moveChange `json:"changes"`
}

// errMoveConflict refuses a move onto a path a store already holds a record
// for: merging two folders' choices is not something to guess.
var errMoveConflict = errors.New("the new path already has a record")

// rebase answers path with old replaced by new, when path is old or lies
// under it -- component-wise, so /a/web2 is not under /a/web.
func rebase(path, oldDir, newDir string) (string, bool) {
	if path == oldDir {
		return newDir, true
	}
	if rest, ok := strings.CutPrefix(path, oldDir+string(filepath.Separator)); ok {
		return filepath.Join(newDir, rest), true
	}

	return "", false
}

// moveKeys plans the move of keys: each change, or errMoveConflict when a
// moved key would land on one that stays.
func moveKeys(store string, keys []string, oldDir, newDir string) ([]moveChange, error) {
	var changes []moveChange
	staying := map[string]bool{}
	for _, k := range keys {
		if to, ok := rebase(k, oldDir, newDir); ok {
			changes = append(changes, moveChange{Store: store, From: k, To: to})
		} else {
			staying[k] = true
		}
	}
	for _, c := range changes {
		if staying[c.To] {
			return nil, fmt.Errorf("%s: %s: %w", store, c.To, errMoveConflict)
		}
	}
	slices.SortFunc(changes, func(a, b moveChange) int { return strings.Compare(a.From, b.From) })

	return changes, nil
}

// moveDir is `kyomei move-dir OLD NEW [--apply] [--json]`: every record kyomei
// keeps for the Claude Code folder OLD -- or for folders under it -- is
// re-keyed to NEW. A dry run unless --apply, as `team access --sweep`. Exit 0
// when something moves (or would), 2 when nothing is recorded under OLD, 1 on
// a refusal (the host, nested paths, a NEW already recorded).
//
// Nothing is moved on disk, and only kyomei's records change: Zeo moves the
// folder and its own stores, then calls this.
func (a *app) moveDir(ctx context.Context, args []string) error {
	oldDir, newDir, rest := "", "", args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		oldDir, rest = rest[0], rest[1:]
	}
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		newDir, rest = rest[0], rest[1:]
	}
	fs := newFlags("move-dir")
	apply := fs.Bool("apply", false, "write the change; without it, print what would change")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, rest, 0); err != nil {
		return err
	}
	if oldDir == "" || newDir == "" {
		return usageError{"move-dir needs OLD and NEW"}
	}
	oldDir, newDir, err := a.moveDirPaths(oldDir, newDir)
	if err != nil {
		return err
	}

	changes, err := a.planMove(oldDir, newDir)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Fprintf(a.stderr, "kyomei: nothing is recorded under %s\n", oldDir)
		if *asJSON {
			_ = writeJSON(a.stdout, moveDirView{SchemaVersion: schemaVersion, Old: oldDir, New: newDir, Changes: []moveChange{}})
		}

		return errNothingToDo
	}
	if *apply {
		if changes, err = a.applyMove(ctx, oldDir, newDir); err != nil {
			return err
		}
		a.moveHoldings(ctx, oldDir, newDir)
		a.keyring.Events.Emit(ctx, observability.EventDirMoved,
			slog.String("old", oldDir), slog.String("new", newDir), slog.Int("records", len(changes)))
	}

	if *asJSON {
		if err := writeJSON(a.stdout, moveDirView{SchemaVersion: schemaVersion, Old: oldDir, New: newDir, Applied: *apply, Changes: changes}); err != nil {
			return err
		}
	} else {
		verb := map[bool]string{true: "moved", false: "would move"}[*apply]
		for _, c := range changes {
			fmt.Fprintf(a.stdout, "%s\t%s\t%s\t%s\n", verb, c.Store, c.From, c.To)
		}
	}
	if !*apply {
		fmt.Fprintln(a.stderr, "kyomei: a dry run; nothing was written -- run again with --apply")
	}

	return nil
}

// moveDirPaths makes OLD and NEW absolute and clean, and refuses a move that
// is not one folder to another: the same path, one inside the other, or
// either holding -- or inside -- the host's own Claude Code, which `switch`
// and `restore --host` own.
func (a *app) moveDirPaths(oldDir, newDir string) (string, string, error) {
	var abs [2]string
	for i, p := range []string{oldDir, newDir} {
		v, err := filepath.Abs(p)
		if err != nil {
			return "", "", fmt.Errorf("resolving %s: %w", p, err)
		}
		abs[i] = filepath.Clean(v)
	}
	oldDir, newDir = abs[0], abs[1]
	if _, inside := rebase(newDir, oldDir, newDir); inside {
		return "", "", fmt.Errorf("refusing to move %s onto %s: the new path is the old one or inside it", oldDir, newDir)
	}
	if _, inside := rebase(oldDir, newDir, oldDir); inside {
		return "", "", fmt.Errorf("refusing to move %s onto %s: the old path is inside the new one", oldDir, newDir)
	}
	if host, err := platform.ResolveTarget("", a.getenv, a.home); err == nil {
		for _, p := range []string{oldDir, newDir} {
			_, holdsHost := rebase(host.ConfigDir, p, p)
			_, inHost := rebase(p, host.ConfigDir, host.ConfigDir)
			if holdsHost || inHost {
				return "", "", fmt.Errorf("refusing %s: it is or holds the host's own Claude Code (%s), which only `switch` and `restore --host` write", p, host.ConfigDir)
			}
		}
	}

	return oldDir, newDir, nil
}

// planMove reads every store and plans the move, refusing on any conflict
// before anything is written.
func (a *app) planMove(oldDir, newDir string) ([]moveChange, error) {
	state, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	placement, err := a.placement().Read()
	if err != nil {
		return nil, err
	}
	policy, err := a.keyring.Policies.Read()
	if err != nil {
		return nil, err
	}
	member, joined, err := a.readMemberFile()
	if err != nil {
		return nil, err
	}

	sets := []struct {
		store string
		keys  []string
	}{
		{storeDeliveries, deliveryDirs(state)},
		{storeBindings, slices.Collect(maps.Keys(placement.Bindings))},
		{storeHolds, slices.Collect(maps.Keys(placement.Holds))},
		{storePolicies, slices.Collect(maps.Keys(policy.Dirs))},
	}
	if joined {
		sets = append(sets,
			struct {
				store string
				keys  []string
			}{storeTeamFolders, slices.Collect(maps.Keys(member.Folders))},
			struct {
				store string
				keys  []string
			}{storeTeamMixed, slices.Collect(maps.Keys(member.Mixed))})
	}
	var all []moveChange
	for _, s := range sets {
		changes, err := moveKeys(s.store, s.keys, oldDir, newDir)
		if err != nil {
			return nil, err
		}
		all = append(all, changes...)
	}

	return all, nil
}

func deliveryDirs(state *vault.State) []string {
	dirs := make([]string, 0, len(state.Deliveries))
	for _, d := range state.Deliveries {
		dirs = append(dirs, d.ConfigDir)
	}

	return dirs
}

// applyMove rewrites each store under its own lock, re-planning on the state
// read there. The stores are separate files, so the move is not one
// transaction: a failure names the store it stopped at, and a re-run moves
// what is left (what already moved is no longer under OLD).
func (a *app) applyMove(ctx context.Context, oldDir, newDir string) ([]moveChange, error) {
	var done []moveChange
	stopped := func(store string, err error) ([]moveChange, error) {
		return done, fmt.Errorf("move-dir stopped at %s after %d record(s); run it again to move the rest: %w", store, len(done), err)
	}

	if err := a.store.Update(ctx, func(st *vault.State) error {
		changes, err := moveKeys(storeDeliveries, deliveryDirs(st), oldDir, newDir)
		if err != nil {
			return err
		}
		for i := range st.Deliveries {
			if to, ok := rebase(st.Deliveries[i].ConfigDir, oldDir, newDir); ok {
				st.Deliveries[i].ConfigDir = to
			}
		}
		done = append(done, changes...)

		return nil
	}); err != nil {
		return stopped(storeDeliveries, err)
	}

	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		changes, err := moveKeys(storeBindings, slices.Collect(maps.Keys(f.Bindings)), oldDir, newDir)
		if err != nil {
			return err
		}
		for _, c := range changes {
			f.Bindings[c.To] = f.Bindings[c.From]
			delete(f.Bindings, c.From)
		}
		holds, err := moveKeys(storeHolds, slices.Collect(maps.Keys(f.Holds)), oldDir, newDir)
		if err != nil {
			return err
		}
		for _, c := range holds {
			f.Holds[c.To] = f.Holds[c.From]
			delete(f.Holds, c.From)
		}
		done = append(append(done, changes...), holds...)

		return nil
	}); err != nil {
		return stopped(storeBindings, err)
	}

	if err := a.keyring.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		changes, err := moveKeys(storePolicies, slices.Collect(maps.Keys(f.Dirs)), oldDir, newDir)
		if err != nil {
			return err
		}
		for _, c := range changes {
			f.Dirs[c.To] = f.Dirs[c.From]
			delete(f.Dirs, c.From)
		}
		done = append(done, changes...)

		return nil
	}); err != nil {
		return stopped(storePolicies, err)
	}

	if _, joined, err := a.readMemberFile(); err != nil {
		return stopped(storeTeamFolders, err)
	} else if !joined {
		return done, nil
	}
	var memberErr error
	if err := a.updateMemberFile(ctx, func(m *memberState) {
		folders, err := moveKeys(storeTeamFolders, slices.Collect(maps.Keys(m.Folders)), oldDir, newDir)
		if err != nil {
			memberErr = err

			return
		}
		mixed, err := moveKeys(storeTeamMixed, slices.Collect(maps.Keys(m.Mixed)), oldDir, newDir)
		if err != nil {
			memberErr = err

			return
		}
		for _, c := range folders {
			m.Folders[c.To] = m.Folders[c.From]
			delete(m.Folders, c.From)
		}
		for _, c := range mixed {
			m.Mixed[c.To] = m.Mixed[c.From]
			delete(m.Mixed, c.From)
		}
		done = append(append(done, folders...), mixed...)
	}); err != nil {
		return stopped(storeTeamFolders, err)
	}
	if memberErr != nil {
		return stopped(storeTeamFolders, memberErr)
	}

	return done, nil
}

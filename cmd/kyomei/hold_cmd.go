package main

// hold_cmd.go: `kyomei hold` keeps a folder on its account for a while, so a
// long task is not moved halfway through (ROADMAP 2.10). `policy --off` does
// that too, but has to be undone by hand, and forgets the thresholds.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// holdTimeLayout is how a hold's end is printed to a human, in local time.
const holdTimeLayout = "2006-01-02 15:04"

type holdView struct {
	ConfigDir string    `json:"configDir"`
	Until     time.Time `json:"until"`
}

// heldFolders is every folder on hold now and when it is released. An
// unreadable placement file holds none -- `kyomei list` reports it.
func (a *app) heldFolders() map[string]time.Time {
	out := map[string]time.Time{}
	placement, err := a.placement().Read()
	if err != nil {
		return out
	}
	now := a.now()
	for dir := range placement.Holds {
		if until, held := placement.HeldUntil(dir, now); held {
			out[dir] = until
		}
	}

	return out
}

// hold is `kyomei hold --config-dir DIR --for DURATION | --off`, and
// `kyomei hold --list`.
func (a *app) hold(ctx context.Context, args []string) error {
	fs := newFlags("hold")
	dir := fs.String("config-dir", "", "the Claude Code configuration directory to keep on its account")
	length := fs.Duration("for", 0, "how long, like 4h or 90m")
	off := fs.Bool("off", false, "release the directory now")
	list := fs.Bool("list", false, "list the directories on hold")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	if *list {
		if *dir != "" || *off || *length != 0 {
			return usageError{"hold --list takes no other choice"}
		}

		return a.listHolds(*asJSON)
	}
	if *dir == "" || *off == (*length != 0) || *length < 0 {
		return usageError{"hold needs --config-dir and exactly one of --for DURATION, --off"}
	}
	if err := refuseZeoProjectRoot(*dir); err != nil {
		return err
	}
	configDir, err := a.configDir(*dir)
	if err != nil {
		return err
	}
	if *off {
		return a.release(ctx, configDir)
	}
	until := a.now().Add(*length).UTC().Truncate(time.Second)
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		f.Hold(configDir, until)

		return nil
	}); err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int `json:"schemaVersion"`
			holdView
		}{schemaVersion, holdView{configDir, until}})
	}
	fmt.Fprintf(a.stdout, "%s\t%s\n", configDir, until.Local().Format(holdTimeLayout))

	return nil
}

func (a *app) listHolds(asJSON bool) error {
	held := a.heldFolders()
	views := make([]holdView, 0, len(held))
	for dir, until := range held {
		views = append(views, holdView{dir, until})
	}
	slices.SortFunc(views, func(x, y holdView) int { return x.Until.Compare(y.Until) })
	if asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int        `json:"schemaVersion"`
			Holds         []holdView `json:"holds"`
		}{schemaVersion, views})
	}
	if len(views) == 0 {
		return errNothingToDo
	}
	for _, v := range views {
		fmt.Fprintf(a.stdout, "%s\t%s\n", v.ConfigDir, v.Until.Local().Format(holdTimeLayout))
	}

	return nil
}

// release ends dir's hold now, and brings it to the active account when it
// follows it.
func (a *app) release(ctx context.Context, dir string) error {
	had := false
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		had = f.Unhold(dir)

		return nil
	}); err != nil {
		return err
	}
	if !had {
		return errNothingToDo
	}
	if err := a.catchUp(ctx, dir); err != nil {
		return fmt.Errorf("%s is released, but keeps its old badge until the next deliver: %w", dir, err)
	}

	return nil
}

// endHolds drops the holds whose time has passed. A folder that follows the
// active account goes to it first: the swap it sat out will not happen again.
// One whose locks are held keeps its lapsed entry, which holds nothing, so the
// next run tries again.
func (a *app) endHolds(ctx context.Context) {
	placement, err := a.placement().Read()
	if err != nil {
		return
	}
	now := a.now()
	for dir := range placement.Holds {
		if _, held := placement.HeldUntil(dir, now); held {
			continue
		}
		err := a.catchUp(platform.WithBriefLocks(ctx), dir)
		if errors.Is(err, platform.ErrLockTimeout) {
			continue
		}
		if err != nil {
			fmt.Fprintf(a.stderr, "kyomei: the hold on %s ended, but it keeps its old badge for now: %v\n", dir, err)
		}
		if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
			// Held again meanwhile: that entry is not the one that lapsed.
			if _, held := f.HeldUntil(dir, now); !held {
				f.Unhold(dir)
			}

			return nil
		}); err != nil {
			fmt.Fprintln(a.stderr, "kyomei: recording the end of a hold:", err)
		}
	}
}

// catchUp gives a folder following the active account its badge, when the
// folder holds one of kyomei's. Any other folder is left as it is.
func (a *app) catchUp(ctx context.Context, dir string) error {
	if !a.followers()[dir] {
		return nil
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	if !a.folderHolds(state, dir) {
		return nil
	}

	return a.applyBinding(ctx, dir)
}

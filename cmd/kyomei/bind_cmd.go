package main

// bind_cmd.go: `kyomei bind`, and the folders that change account because the
// active one did. Split out of accounts_sync.go in 0.12.0.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// bind records which account a folder uses. When the folder already holds a
// badge, it gets the new choice's at once: a binding that waited for the next
// agent start would show one account and serve another. When that write fails
// the binding stays recorded and the command fails, saying both.
func (a *app) bind(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	fs := newFlags("bind")
	dir := fs.String("config-dir", "", "the Claude Code configuration directory")
	active := fs.Bool("active", false, "follow the active account")
	ownLogin := fs.Bool("own-login", false, "keep the folder's own login; kyomei takes its badge out and writes nothing there")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	// REF may lead (`bind t4 --config-dir D`) or follow the flags, as the
	// usage line writes it.
	if err := fs.Parse(rest); err != nil {
		return usageError{fmt.Sprintf("bind: %v", err)}
	}
	if fs.NArg() > 1 || (ref != "" && fs.NArg() > 0) {
		return usageError{fmt.Sprintf("bind: unexpected arguments %q", fs.Args())}
	}
	if ref == "" {
		ref = fs.Arg(0)
	}
	chosen := 0
	for _, set := range []bool{ref != "", *active, *ownLogin} {
		if set {
			chosen++
		}
	}
	if *dir == "" || chosen != 1 {
		return usageError{"bind needs --config-dir and exactly one of REF, --active, --own-login"}
	}
	if err := refuseZeoProjectRoot(*dir); err != nil {
		return err
	}
	if err := a.refuseHostConfig(*dir); err != nil {
		return err
	}
	configDir, err := a.configDir(*dir)
	if err != nil {
		return err
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	binding := strategy.Binding{Ref: strategy.RefActive}
	switch {
	case *ownLogin:
		binding.Ref = strategy.RefOwnLogin
	case ref != "":
		placed, err := a.resolvePlaced(state, ref)
		if err != nil {
			return err
		}
		binding = placed.asRef()
	}
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		f.Bind(configDir, binding)

		return nil
	}); err != nil {
		return err
	}
	if binding.Ref == strategy.RefActive {
		if err := a.dropFollowerPolicy(ctx, configDir); err != nil {
			return err
		}
	}

	if binding.Ref == strategy.RefOwnLogin {
		if err := a.leaveToOwnLogin(ctx, state, configDir); err != nil {
			return fmt.Errorf("the binding is recorded, but %w", err)
		}
	} else if a.folderHolds(state, configDir) {
		if err := a.applyBinding(ctx, configDir); err != nil {
			return fmt.Errorf("the binding is recorded, but %s keeps its old badge until the next deliver: %w", configDir, err)
		}
	}
	if *asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int    `json:"schemaVersion"`
			ConfigDir     string `json:"configDir"`
			Binding       string `json:"binding"`
		}{schemaVersion, configDir, binding.Ref})
	}
	fmt.Fprintf(a.stdout, "%s\t%s\n", configDir, binding.Ref)

	return nil
}

// applyBinding writes dir the badge its binding now names, quietly: the caller
// prints its own answer. A failure does not undo the binding -- the next
// deliver tries again.
func (a *app) applyBinding(ctx context.Context, dir string) error {
	quiet := *a
	quiet.stdout = io.Discard

	return quiet.deliverBound(ctx, dir, false)
}

// redeliverFollowers moves every folder following the active account, after
// the active one changed, onto the new one. A folder that holds nothing yet
// waits for its first deliver, and one on hold for the end of it (endHolds). A
// folder whose locks are held is tried again after the others, with the usual
// patience: nothing else would come back for it.
func (a *app) redeliverFollowers(ctx context.Context) {
	placement, err := a.placement().Read()
	if err != nil {
		fmt.Fprintln(a.stderr, "kyomei: reading the folder bindings:", err)

		return
	}
	state, err := a.store.Read()
	if err != nil {
		return
	}
	now := a.now()
	var dirs []string
	for dir, b := range placement.Bindings {
		if b.Ref != strategy.RefActive || !a.folderHolds(state, dir) {
			continue
		}
		if until, held := placement.HeldUntil(dir, now); held {
			fmt.Fprintf(a.stderr, "kyomei: %s follows the active account, but is on hold until %s; it moves then\n", dir, until.Local().Format(holdTimeLayout))

			continue
		}
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	report := func(dir string, err error) {
		if err != nil {
			fmt.Fprintf(a.stderr, "kyomei: %s keeps its old badge for now: %v\n", dir, err)

			return
		}
		fmt.Fprintf(a.stderr, "kyomei: %s follows the active account; it moved with it\n", dir)
	}
	var busy []string
	for _, dir := range dirs {
		err := a.applyBinding(platform.WithBriefLocks(ctx), dir)
		if errors.Is(err, platform.ErrLockTimeout) {
			busy = append(busy, dir)

			continue
		}
		report(dir, err)
	}
	for _, dir := range busy {
		report(dir, a.applyBinding(ctx, dir))
	}
}

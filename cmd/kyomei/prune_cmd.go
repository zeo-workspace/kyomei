package main

// prune_cmd.go: `kyomei prune` drops the records of folders that are gone. A
// delivery to a missing folder is forgotten by the next redelivery; a binding,
// a policy and a hold were kept for ever -- 1,568 of 1,582 bindings on one
// machine (2026-12-20), most left by test runs in /tmp.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// prunedRecord is one record dropped, or that would be.
type prunedRecord struct {
	Store     string `json:"store"`
	ConfigDir string `json:"configDir"`
}

// prune is `kyomei prune [--under DIR] [--apply] [--json]`. A dry run unless
// --apply: a folder on a disk that is not mounted looks gone too, and only the
// operator can tell.
func (a *app) prune(ctx context.Context, args []string) error {
	flags := newFlags("prune")
	under := flags.String("under", "", "only folders at or under DIR")
	apply := flags.Bool("apply", false, "drop them; without it, print what would be dropped")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	root := ""
	if *under != "" {
		abs, err := filepath.Abs(*under)
		if err != nil {
			return fmt.Errorf("resolving %s: %w", *under, err)
		}
		root = abs
	}
	gone := func(dir string) bool {
		if root != "" && root != string(filepath.Separator) {
			if _, inside := rebase(dir, root, root); !inside {
				return false
			}
		}
		// Only "does not exist" counts: a folder that cannot be looked at
		// -- no permission, an I/O error -- is not known to be gone.
		_, err := os.Lstat(dir)

		return errors.Is(err, fs.ErrNotExist)
	}

	records, err := a.pruneStores(ctx, gone, *apply)
	if err != nil {
		return err
	}
	if *apply && len(records) > 0 {
		a.keyring.Events.Emit(ctx, observability.EventRecordsPruned, slog.Int("records", len(records)))
	}
	if *asJSON {
		if err := writeJSON(a.stdout, struct {
			SchemaVersion int            `json:"schemaVersion"`
			Applied       bool           `json:"applied"`
			Records       []prunedRecord `json:"records"`
		}{schemaVersion, *apply, records}); err != nil {
			return err
		}
	}
	if len(records) == 0 {
		return errNothingToDo
	}
	if !*asJSON {
		verb := map[bool]string{true: "dropped", false: "would drop"}[*apply]
		for _, r := range records {
			fmt.Fprintf(a.stdout, "%s\t%s\t%s\n", verb, r.Store, r.ConfigDir)
		}
	}
	if !*apply {
		fmt.Fprintf(a.stderr, "kyomei: a dry run; nothing was written -- run again with --apply to drop %d record(s)\n", len(records))
	}

	return nil
}

// pruneStores finds each store's records of folders that are gone, and drops
// them when apply is set -- judged again under the store's own lock.
func (a *app) pruneStores(ctx context.Context, gone func(string) bool, apply bool) ([]prunedRecord, error) {
	records := []prunedRecord{}
	sweep := func(store string, dirs []string, drop func(string)) {
		slices.Sort(dirs)
		for _, dir := range dirs {
			if !gone(dir) {
				continue
			}
			records = append(records, prunedRecord{store, dir})
			drop(dir)
		}
	}
	placement := func(f *strategy.PlacementFile) error {
		sweep(storeBindings, slices.Collect(maps.Keys(f.Bindings)), f.Unbind)
		sweep(storeHolds, slices.Collect(maps.Keys(f.Holds)), func(dir string) { f.Unhold(dir) })

		return nil
	}
	policies := func(f *strategy.PolicyFile) error {
		sweep(storePolicies, slices.Collect(maps.Keys(f.Dirs)), func(dir string) { delete(f.Dirs, dir) })

		return nil
	}

	if apply {
		if err := a.placement().Update(ctx, placement); err != nil {
			return nil, err
		}
		if err := a.keyring.Policies.Update(ctx, policies); err != nil {
			return nil, fmt.Errorf("the bindings were pruned, the policies were not; run it again: %w", err)
		}
	} else {
		// The same sweeps on copies read from disk and never written back.
		p, err := a.placement().Read()
		if err != nil {
			return nil, err
		}
		q, err := a.keyring.Policies.Read()
		if err != nil {
			return nil, err
		}
		_, _ = placement(p), policies(q)
	}
	slices.SortStableFunc(records, func(x, y prunedRecord) int { return strings.Compare(x.ConfigDir, y.ConfigDir) })

	return records, nil
}

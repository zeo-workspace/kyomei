package main

// `kyomei prune`: bindings, policies and holds outlived the folders they were
// for -- 1,568 of 1,582 bindings on one machine (2026-12-20).

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/strategy"
)

func TestPruneDropsOnlyTheRecordsOfFoldersThatAreGone(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	s := moveDirSandbox{cliHost: h}
	ctx := context.Background()
	alive, gone := h.jail(t, "alive"), filepath.Join(h.root, "tmp", "gone", "claude")
	elsewhere := filepath.Join(h.root, "tmp2", "gone", "claude")
	locked := filepath.Join(h.root, "locked", "claude")
	if err := s.placementStore().Update(ctx, func(f *strategy.PlacementFile) error {
		for _, dir := range []string{alive, gone, elsewhere, locked} {
			f.Bind(dir, strategy.Binding{Ref: strategy.RefActive})
		}
		f.Hold(gone, time.Now().Add(time.Hour))

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.policyStore().Update(ctx, func(f *strategy.PolicyFile) error {
		f.Set(alive, strategy.Policy{Weekly: 90})
		f.Set(gone, strategy.Policy{Weekly: 90})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A parent nobody may look into: the folder is not known to be gone.
	if err := os.MkdirAll(filepath.Dir(locked), 0o700); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Dir(locked), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(locked), 0o700) })
	}
	bindings := func() map[string]strategy.Binding {
		t.Helper()
		f, err := s.placementStore().Read()
		if err != nil {
			t.Fatal(err)
		}

		return f.Bindings
	}

	code, stdout, stderr := runCLIWith(ctx, "prune", "--under", filepath.Join(h.root, "tmp"))
	if code != exitActed || !strings.Contains(stderr, "dry run") || strings.Count(stdout, "would drop") != 3 {
		t.Fatalf("dry run exit %d:\n%s%s", code, stdout, stderr)
	}
	if len(bindings()) != 4 {
		t.Fatal("a dry run wrote something")
	}

	code, stdout, _ = runCLIWith(ctx, "prune", "--under", filepath.Join(h.root, "tmp"), "--apply", "--json")
	var view struct {
		Applied bool
		Records []prunedRecord
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil || code != exitActed || !view.Applied || len(view.Records) != 3 {
		t.Fatalf("--under --apply exit %d (%v): %s", code, err, stdout)
	}
	if b := bindings(); len(b) != 3 || b[elsewhere].Ref == "" {
		t.Fatalf("bindings = %v, want only %s dropped: tmp2 is not under tmp", b, gone)
	}

	mustRun(t, "prune", "--apply")
	b := bindings()
	if b[alive].Ref == "" || b[elsewhere].Ref != "" || (os.Geteuid() != 0 && b[locked].Ref == "") {
		t.Errorf("bindings = %v", b)
	}
	policies, err := s.policyStore().Read()
	if err != nil || len(policies.Dirs) != 1 || policies.Dirs[alive].Policy.Weekly != 90 {
		t.Errorf("policies = %+v (%v)", policies, err)
	}
	if code, _, _ := runCLIWith(ctx, "prune", "--apply"); code != exitNothing {
		t.Errorf("nothing left: exit %d, want 2", code)
	}
}

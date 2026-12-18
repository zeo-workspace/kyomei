package main

// `kyomei move-dir OLD NEW [--apply] [--json]` (hub docs/SPIKE-6.79-6.82.md,
// §6.82): a Zeo project moved, so its Claude Code folder has a new path, and
// kyomei's own records keyed by the old one -- vault deliveries, placement
// bindings, swap policies, the team folders of a member -- follow it. A dry
// run unless --apply, as `team access --sweep`.

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

type moveDirSandbox struct {
	*cliHost
	old, new string
}

func (s moveDirSandbox) placementStore() *strategy.PlacementStore {
	return &strategy.PlacementStore{Path: filepath.Join(s.root, "xdg-data", "kyomei", "placement.json")}
}

func (s moveDirSandbox) policyStore() *strategy.PolicyStore {
	return &strategy.PolicyStore{Path: filepath.Join(s.root, "xdg-data", "kyomei", "policy.json")}
}

func (s moveDirSandbox) memberPath() string {
	return filepath.Join(s.root, "xdg-config", "kyomei", "member.json")
}

// newMoveDirSandbox seeds every store with the old folder: delivered account
// 1, bound to account 2 ("home"), a policy, and a member's team folder (also
// mixed). An unrelated folder sits in each store, which must not move.
func newMoveDirSandbox(t *testing.T) moveDirSandbox {
	t.Helper()
	h := newCLIHost(t, false)
	t.Setenv("XDG_STATE_HOME", filepath.Join(h.root, "xdg-state"))
	h.seedTwo(t)
	s := moveDirSandbox{
		cliHost: h,
		old:     filepath.Join(h.root, "zeo", "projects", "web-aaaa", "claude"),
		new:     filepath.Join(h.root, "zeo", "projects", "site-bbbb", "claude"),
	}
	other := filepath.Join(h.root, "zeo", "projects", "api-cccc", "claude")
	ctx := context.Background()
	if err := h.store.Update(ctx, func(st *vault.State) error {
		st.RecordDelivery(s.old, 1)
		st.RecordDelivery(other, 1)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.placementStore().Update(ctx, func(f *strategy.PlacementFile) error {
		f.Bind(s.old, strategy.Binding{Ref: "2", AccountUUID: "acct-b", Email: "b@example.invalid"})
		f.Bind(other, strategy.Binding{Ref: strategy.RefActive})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.policyStore().Update(ctx, func(f *strategy.PolicyFile) error {
		f.Set(s.old, strategy.Policy{FiveHour: 90, Weekly: 80})
		f.Set(other, strategy.Policy{FiveHour: 50})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.seedTeam(t, map[string]int{s.old: 4, other: 5}, teamAccount{Number: 4}, teamAccount{Number: 5})
	s.setMixed(t, map[string]int{s.old: 1})

	return s
}

func (s moveDirSandbox) setMixed(t *testing.T, mixed map[string]int) {
	t.Helper()
	raw, err := os.ReadFile(s.memberPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["mixed"] = mixed
	writeCLIFile(t, s.memberPath(), doc)
}

func (s moveDirSandbox) files() []string {
	return []string{s.placementStore().Path, s.policyStore().Path, s.memberPath(), filepath.Join(s.root, "data", "v.json")}
}

// keys reports, per store, whether old and new are keys there.
func (s moveDirSandbox) keys(t *testing.T) map[string][2]bool {
	t.Helper()
	out := map[string][2]bool{}
	state, err := s.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	has := func(dir string) bool {
		return slices.ContainsFunc(state.Deliveries, func(d vault.Delivery) bool { return d.ConfigDir == dir })
	}
	out["deliveries"] = [2]bool{has(s.old), has(s.new)}
	placement, err := s.placementStore().Read()
	if err != nil {
		t.Fatal(err)
	}
	_, o := placement.Bindings[s.old]
	_, n := placement.Bindings[s.new]
	out["bindings"] = [2]bool{o, n}
	policy, err := s.policyStore().Read()
	if err != nil {
		t.Fatal(err)
	}
	_, o = policy.Dirs[s.old]
	_, n = policy.Dirs[s.new]
	out["policies"] = [2]bool{o, n}
	raw, err := os.ReadFile(s.memberPath())
	if err != nil {
		t.Fatal(err)
	}
	var member memberState
	if err := json.Unmarshal(raw, &member); err != nil {
		t.Fatal(err)
	}
	_, o = member.Folders[s.old]
	_, n = member.Folders[s.new]
	out["team-folders"] = [2]bool{o, n}
	_, o = member.Mixed[s.old]
	_, n = member.Mixed[s.new]
	out["team-mixed"] = [2]bool{o, n}

	return out
}

type moveDirJSON struct {
	SchemaVersion int    `json:"schemaVersion"`
	Old           string `json:"old"`
	New           string `json:"new"`
	Applied       bool   `json:"applied"`
	Changes       []struct {
		Store string `json:"store"`
		From  string `json:"from"`
		To    string `json:"to"`
	} `json:"changes"`
}

func TestMoveDirIsADryRunByDefault(t *testing.T) {
	s := newMoveDirSandbox(t)
	snap := cliSnapshot(t, s.files()...)

	code, stdout, stderr := runCLIWith(context.Background(), "move-dir", s.old, s.new, "--json")
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	var view moveDirJSON
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("--json: %v", err)
	}
	if view.Applied || view.Old != s.old || view.New != s.new {
		t.Errorf("--json = %+v, want a dry run from old to new", view)
	}
	var stores []string
	for _, c := range view.Changes {
		stores = append(stores, c.Store)
		if c.From != s.old || c.To != s.new {
			t.Errorf("change %+v does not go from old to new", c)
		}
	}
	slices.Sort(stores)
	if want := []string{"bindings", "deliveries", "policies", "team-folders", "team-mixed"}; !slices.Equal(stores, want) {
		t.Errorf("stores = %v, want %v", stores, want)
	}
	if !strings.Contains(stderr, "--apply") {
		t.Errorf("the dry run does not say how to apply it: %s", stderr)
	}
	cliRequireUnchanged(t, "dry run", snap)
}

func TestMoveDirApplyMovesEveryStoreAndOnlyTheFolder(t *testing.T) {
	s := newMoveDirSandbox(t)
	policyBefore, err := s.policyStore().Read()
	if err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLIWith(context.Background(), "move-dir", s.old, s.new, "--apply")
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if lines := strings.Count(stdout, "\n"); lines != 5 {
		t.Errorf("stdout has %d line(s), want one per change (5):\n%s", lines, stdout)
	}
	for store, k := range s.keys(t) {
		if k != [2]bool{false, true} {
			t.Errorf("%s: old present %t, new present %t; want only new", store, k[0], k[1])
		}
	}
	// What the records said is kept, under the new key.
	placement, _ := s.placementStore().Read()
	if b := placement.Bindings[s.new]; b.Ref != "2" || b.AccountUUID != "acct-b" {
		t.Errorf("binding = %+v, want account 2's", b)
	}
	policy, _ := s.policyStore().Read()
	if policy.Dirs[s.new].Policy.FiveHour != policyBefore.Dirs[s.old].Policy.FiveHour {
		t.Error("the policy changed while moving")
	}
	if len(policy.Dirs) != 2 || len(placement.Bindings) != 2 {
		t.Error("an unrelated folder was moved or dropped")
	}
	state, _ := s.store.Read()
	if len(state.Deliveries) != 2 {
		t.Errorf("%d deliveries, want 2", len(state.Deliveries))
	}

	// Idempotent: nothing left under the old path.
	if code, _, _ := runCLIWith(context.Background(), "move-dir", s.old, s.new, "--apply"); code != exitNothing {
		t.Errorf("second run exit %d, want %d", code, exitNothing)
	}
}

// Zeo may name the project's directory rather than its claude/ folder: every
// record under the old directory moves with it.
func TestMoveDirMovesWhatIsUnderTheOldDirectory(t *testing.T) {
	s := newMoveDirSandbox(t)
	oldRoot, newRoot := filepath.Dir(s.old), filepath.Dir(s.new)

	if code, _, stderr := runCLIWith(context.Background(), "move-dir", oldRoot, newRoot, "--apply"); code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for store, k := range s.keys(t) {
		if k != [2]bool{false, true} {
			t.Errorf("%s: old present %t, new present %t; want only new", store, k[0], k[1])
		}
	}
}

func TestMoveDirWithNothingUnderOldExitsTwo(t *testing.T) {
	s := newMoveDirSandbox(t)
	snap := cliSnapshot(t, s.files()...)
	// A sibling sharing a prefix is not under the old folder.
	code, _, stderr := runCLIWith(context.Background(), "move-dir", s.old[:len(s.old)-1], s.new, "--apply")
	if code != exitNothing {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitNothing, stderr)
	}
	cliRequireUnchanged(t, "nothing to move", snap)
}

func TestMoveDirRefusesANewPathAlreadyInUse(t *testing.T) {
	s := newMoveDirSandbox(t)
	if err := s.policyStore().Update(context.Background(), func(f *strategy.PolicyFile) error {
		f.Set(s.new, strategy.Policy{FiveHour: 10})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap := cliSnapshot(t, s.files()...)

	code, _, stderr := runCLIWith(context.Background(), "move-dir", s.old, s.new, "--apply")
	if code != exitError {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitError, stderr)
	}
	if !strings.Contains(stderr, "policies") || !strings.Contains(stderr, s.new) {
		t.Errorf("the refusal does not name the store and the path: %s", stderr)
	}
	cliRequireUnchanged(t, "conflict", snap)
}

func TestMoveDirRefusesTheHostAndWhatHoldsIt(t *testing.T) {
	s := newMoveDirSandbox(t)
	snap := cliSnapshot(t, s.files()...)
	for _, args := range [][]string{
		{s.configDir, s.new},
		{s.old, s.configDir},
		{s.home, s.new},
		{s.old, filepath.Join(s.old, "nested")},
		{s.old, s.old},
	} {
		code, _, stderr := runCLIWith(context.Background(), append([]string{"move-dir"}, append(args, "--apply")...)...)
		if code != exitError || !strings.Contains(stderr, "refusing") || strings.Contains(stderr, "usage:") {
			t.Errorf("move-dir %v: exit %d, want %d with a refusal; stderr: %s", args, code, exitError, stderr)
		}
	}
	cliRequireUnchanged(t, "refused", snap)
}

func TestMoveDirNeedsTwoPaths(t *testing.T) {
	newMoveDirSandbox(t)
	if code, _, _ := runCLIWith(context.Background(), "move-dir", "/only-one"); code != exitError {
		t.Errorf("exit %d, want %d", code, exitError)
	}
}

// TestMoveDirZeoContract runs the exact argv Zeo's patch 0394 sends
// (zeo_kyomei KyomeiCli::move_dir: OLD NEW --apply --json) and checks the
// keys its parser reads: schemaVersion 1 and changes[] of store/from/to.
// Exit 2 on the second run is what Zeo reads as "nothing to move".
func TestMoveDirZeoContract(t *testing.T) {
	s := newMoveDirSandbox(t)

	code, stdout, stderr := runCLIWith(context.Background(), "move-dir", s.old, s.new, "--apply", "--json")
	if code != exitActed {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("--json: %v", err)
	}
	keys := slices.Sorted(maps.Keys(raw))
	if want := []string{"applied", "changes", "new", "old", "schemaVersion"}; !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
	var view moveDirJSON
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	if view.SchemaVersion != 1 || !view.Applied || len(view.Changes) != 5 {
		t.Errorf("--json = %+v, want schemaVersion 1, applied, five changes", view)
	}
	var change []map[string]json.RawMessage
	if err := json.Unmarshal(raw["changes"], &change); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(change[0])); !slices.Equal(got, []string{"from", "store", "to"}) {
		t.Errorf("change keys = %v, want from/store/to", got)
	}

	if code, _, _ := runCLIWith(context.Background(), "move-dir", s.old, s.new, "--apply", "--json"); code != exitNothing {
		t.Errorf("second run exit %d, want %d", code, exitNothing)
	}
}

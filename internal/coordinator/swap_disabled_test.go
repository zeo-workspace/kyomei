package coordinator

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A disabled account (`kyomei disable`, hub docs/ACCOUNTS-SYNC-PROPOSAL.md) is
// no swap target: Candidates marks it ineligible, the others keep theirs.
func TestCandidatesHoldADisabledAccountOut(t *testing.T) {
	dir := t.TempDir()
	store := vault.New(platform.Paths{VaultFile: filepath.Join(dir, "v.json"), KeyFile: filepath.Join(dir, "k")})
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "u1", Email: "a@example.invalid", OAuth: []byte(`{}`)})
		st.Upsert(vault.Account{AccountUUID: "u2", Email: "b@example.invalid", OAuth: []byte(`{}`)})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	placement := &strategy.PlacementStore{Path: filepath.Join(dir, "placement.json")}
	if err := placement.Update(context.Background(), func(f *strategy.PlacementFile) error {
		f.SetDisabled(strategy.AccountRef{Ref: "2", AccountUUID: "u2"}, true)
		// A stale entry for another account in slot 1 holds nothing out.
		f.SetDisabled(strategy.AccountRef{Ref: "1", AccountUUID: "someone-else"}, true)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	k := &Keyring{Store: store, Placement: placement}
	got, err := k.Candidates()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Eligible || got[1].Eligible {
		t.Fatalf("candidates = %+v, want 1 eligible and 2 held out", got)
	}
}

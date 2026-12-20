package coordinator

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// swapRig is a vault with two accounts, a project folder delivered on account
// 1 under a policy, and a quota cache the test fills.
type swapRig struct {
	*fixture
	dir string
}

func newSwapRig(t *testing.T, policy strategy.Policy) *swapRig {
	t.Helper()
	f := newFixture(t)
	ctx := context.Background()
	for _, name := range []string{"one", "two"} {
		dir := f.login(t, name, 8*time.Hour)
		// Two distinct accounts: the fixture's login writes one identity.
		writeJSON(t, filepath.Join(dir, ".claude.json"), map[string]any{
			"oauthAccount": map[string]any{"accountUuid": "acct-" + name, "emailAddress": name + "@example.invalid"},
		})
		if _, _, err := f.keyring.Adopt(ctx, dir, name, false); err != nil {
			t.Fatal(err)
		}
	}
	f.keyring.QuotaStore = &quota.Store{Path: filepath.Join(f.root, "state", "quota.json")}
	f.keyring.Policies = &strategy.PolicyStore{Path: filepath.Join(f.root, "data", "policy.json")}

	dir := filepath.Join(f.root, "project", "claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.keyring.Deliver(ctx, "1", dir); err != nil {
		t.Fatal(err)
	}
	if err := f.keyring.Policies.Update(ctx, func(p *strategy.PolicyFile) error {
		p.Set(dir, policy)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return &swapRig{fixture: f, dir: dir}
}

func (r *swapRig) usage(t *testing.T, account int, fiveHour float64) {
	t.Helper()
	reading := quota.Reading{
		ReadAt:     testNow,
		ExtraState: quota.ExtraOff,
		Windows:    []quota.Window{{Name: quota.FiveHour, Percent: fiveHour, ResetsAt: testNow.Add(time.Hour)}},
	}
	if err := r.keyring.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.Record(account, reading, nil, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (r *swapRig) deliveredTo(t *testing.T) int {
	t.Helper()
	state, err := r.keyring.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range state.Deliveries {
		if d.ConfigDir == r.dir {
			return d.Account
		}
	}

	return 0
}

func TestAutoSwapMovesAFolderOverItsThresholdInPlace(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)

	results, err := rig.keyring.AutoSwap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !results[0].Swapped || results[0].From != 1 || results[0].To != 2 {
		t.Fatalf("results = %+v", results)
	}
	if got := rig.deliveredTo(t); got != 2 {
		t.Errorf("the folder is on account %d, want 2", got)
	}
	creds := readDoc(t, filepath.Join(rig.dir, ".credentials.json"))
	if _, hasRefresh := creds["claudeAiOauth"]; !hasRefresh {
		t.Error("no account block in the folder after the swap")
	}
	policies, _ := rig.keyring.Policies.Read()
	if entry := policies.Dirs[rig.dir]; !entry.LastSwapAt.Equal(testNow) || entry.LastSwapTo != 2 {
		t.Errorf("policy state = %+v", entry)
	}

	// The cooldown holds a second run, even if the new account is over too.
	rig.usage(t, 2, 99)
	results, _ = rig.keyring.AutoSwap(context.Background())
	if results[0].Swapped || results[0].Reason != strategy.ReasonCooldown {
		t.Errorf("second run = %+v", results)
	}
}

func TestAutoSwapWarnsOncePerEpisodeWhenNoAccountHasRoom(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 93)

	first, _ := rig.keyring.AutoSwap(context.Background())
	second, _ := rig.keyring.AutoSwap(context.Background())
	if !first[0].Exhausted || !first[0].Notify || !second[0].Exhausted || second[0].Notify {
		t.Errorf("first = %+v, second = %+v: warn once, keep reporting", first, second)
	}
	if got := rig.deliveredTo(t); got != 1 {
		t.Errorf("an exhausted folder moved to %d", got)
	}

	// Under again: the episode closes, and a later one warns again.
	rig.usage(t, 1, 20)
	_, _ = rig.keyring.AutoSwap(context.Background())
	policies, _ := rig.keyring.Policies.Read()
	if !policies.Dirs[rig.dir].ExhaustedAt.IsZero() {
		t.Error("the exhausted mark outlived the episode")
	}
}

func TestAutoSwapSkipsAFolderNoLongerDelivered(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	if err := rig.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.ForgetDelivery(rig.dir)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	results, err := rig.keyring.AutoSwap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Swapped || results[0].Reason != "not-delivered" {
		t.Errorf("results = %+v", results)
	}
}

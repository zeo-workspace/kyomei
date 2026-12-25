package coordinator

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

func readingAt(percent float64) quota.Reading {
	return quota.Reading{Windows: []quota.Window{{Name: "five_hour", Percent: percent, ResetsAt: testNow.Add(2 * time.Hour)}}, ExtraState: quota.ExtraOff, ReadAt: testNow}
}

// A member learns the usage of the accounts it was assigned, from the
// coordinator's cache -- and of no other account.
func TestAMemberReadsTheUsageOfItsOwnAccountsOnly(t *testing.T) {
	s := newServed(t)
	// A second account the member is not assigned.
	if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "other", OAuth: st.Accounts[0].OAuth})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.f.keyring.QuotaStore = &quota.Store{Path: filepath.Join(s.f.root, "quota.json")}
	if err := s.f.keyring.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.Record(1, readingAt(91), nil, testNow)
		c.Record(2, readingAt(12), nil, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.approve(t, 1)

	resp, err := s.member.Quota(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Accounts) != 1 || resp.Accounts[0].Account != 1 || !resp.Accounts[0].Eligible {
		t.Fatalf("quota = %+v, want account 1 only", resp.Accounts)
	}
	var reading quota.Reading
	if err := json.Unmarshal(resp.Accounts[0].Reading, &reading); err != nil || reading.Window("five_hour") == nil || reading.Window("five_hour").Percent != 91 {
		t.Errorf("the reading of account 1 = %s (%v)", resp.Accounts[0].Reading, err)
	}

	// Unsigned, or pending: no numbers.
	stranger := memberOf(t, s.http.URL)
	if _, err := stranger.Quota(context.Background()); err == nil {
		t.Error("a machine that is not a member read usage")
	}
}

// A member's swap is only as good as the coordinator's readings, so an
// account some member receives is read at the in-use cadence even though no
// Claude Code runs on the coordinator itself.
func TestAnAssignedAccountCountsAsInUse(t *testing.T) {
	s := newServed(t)
	s.f.keyring.Sessions = func() []platform.ClaudeSession { return nil }
	state, _ := s.f.keyring.Store.Read()
	if s.f.keyring.accountsInUse(state)[1] {
		t.Fatal("account 1 counts as in use before anyone is assigned it")
	}
	s.approve(t, 1)
	state, _ = s.f.keyring.Store.Read()
	if !s.f.keyring.accountsInUse(state)[1] {
		t.Error("an account a member receives does not count as in use")
	}
}

// A member decides its own swap, so it is told of an ended plan and of the
// operator's date. What it was told before stays true for one that knows
// neither field: an ended account is not eligible.
func TestAMemberLearnsOfAnEndedPlanAndOfTheDate(t *testing.T) {
	s := newServed(t)
	k := s.f.keyring
	k.QuotaStore = &quota.Store{Path: filepath.Join(s.f.root, "quota.json")}
	k.Placement = &strategy.PlacementStore{Path: filepath.Join(s.f.root, "placement.json")}
	s.approve(t, 1)
	ask := func() mesh.AccountQuota {
		t.Helper()
		resp, err := s.member.Quota(context.Background())
		if err != nil || len(resp.Accounts) != 1 {
			t.Fatalf("quota = %+v, %v", resp, err)
		}

		return resp.Accounts[0]
	}

	before := ask()
	raw, _ := json.Marshal(before)
	if !before.Eligible || strings.Contains(string(raw), "planEnd") {
		t.Errorf("with nothing known of its plan: %s", raw)
	}

	ends := testNow.Add(72 * time.Hour)
	if err := k.Placement.Update(context.Background(), func(f *strategy.PlacementFile) error {
		f.SetPlanEnd(strategy.AccountRef{Ref: "1"}, ends)
		// `disable` is this machine's own choice: kyomeid never told a
		// member of one.
		f.SetDisabled(strategy.AccountRef{Ref: "1"}, true)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := ask(); !got.Eligible || got.PlanEnded || !got.PlanEndsAt.Equal(ends) {
		t.Errorf("with a date: %+v", got)
	}

	if err := k.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.RecordPlan(1, "canceled", testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := ask(); got.Eligible || !got.PlanEnded {
		t.Errorf("with an ended plan: %+v", got)
	}
}

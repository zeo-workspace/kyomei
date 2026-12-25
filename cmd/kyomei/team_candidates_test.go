package main

// What a member's swap knows of the team's accounts: the coordinator's answer,
// and this member's own choices about them.

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

func TestTeamCandidatesCarryThePlansEnd(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	theirs, own := now.Add(48*time.Hour), now.Add(24*time.Hour)
	team := []teamAccount{{Number: 4, Email: "d@example.invalid"}, {Number: 5, Email: "e@example.invalid"}}
	accounts := []mesh.AccountQuota{
		{Account: 4, Eligible: true, PlanEndsAt: theirs, Plan: "max/x", Sessions: 2},
		{Account: 5, PlanEnded: true},
	}
	dated := func(ref, email string, at time.Time) *strategy.PlacementFile {
		f := &strategy.PlacementFile{}
		f.SetPlanEnd(strategy.AccountRef{Ref: ref, Email: email}, at)

		return f
	}

	for name, tc := range map[string]struct {
		placement *strategy.PlacementFile
		want      time.Time
	}{
		"the coordinator's date":                      {&strategy.PlacementFile{}, theirs},
		"this member's own date wins":                 {dated("t4", "d@example.invalid", own), own},
		"one given for the account t4 was before":     {dated("t4", "was@example.invalid", own), theirs},
		"one of this machine's own account 4":         {dated("4", "d@example.invalid", own), theirs},
		"an own date that passed says nothing":        {dated("t4", "d@example.invalid", now.Add(-time.Hour)), theirs},
		"an own date for another account of the team": {dated("t5", "e@example.invalid", own), theirs},
	} {
		got := teamCandidates(accounts, team, tc.placement, now)
		if len(got) != 2 || !got[0].EndsAt.Equal(tc.want) || !got[0].Eligible || got[0].Ended || got[0].Plan != "max/x" || got[0].Sessions != 2 {
			t.Errorf("%s: %+v, want account 4 ending %s", name, got, tc.want)
		}
		if len(got) == 2 && !got[1].Ended {
			t.Errorf("%s: account 5's plan ended, and the member does not know: %+v", name, got[1])
		}
	}

	held := &strategy.PlacementFile{}
	held.SetDisabled(strategy.AccountRef{Ref: "t4", Email: "d@example.invalid"}, true)
	if got := teamCandidates(accounts, team, held, now); got[0].Eligible {
		t.Error("an account this member disabled is a target")
	}
}

// A coordinator up to 0.12.0 sends neither field: its accounts are what
// they were.
func TestAnOlderCoordinatorsAccountsHaveNoEnd(t *testing.T) {
	var resp mesh.QuotaResponse
	if err := json.Unmarshal([]byte(`{"accounts":[{"account":4,"eligible":true,"reading":{"windows":[],"readAt":"2026-12-24T10:00:00Z"}}]}`), &resp); err != nil {
		t.Fatal(err)
	}
	got := teamCandidates(resp.Accounts, nil, &strategy.PlacementFile{}, time.Now())
	if len(got) != 1 || !got[0].Eligible || got[0].Ended || !got[0].EndsAt.IsZero() || got[0].Reading == nil {
		t.Errorf("candidates = %+v", got)
	}
}

// The coordinator learned that account 1's plan ended: the member's folder
// leaves it, though its usage is nowhere near the folder's threshold.
func TestATeamFolderLeavesAnAccountWhosePlanEnded(t *testing.T) {
	r := newMemberRig(t)
	if err := r.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "b", Email: "b@example.invalid", OAuth: cliOAuth("b")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := r.cli(context.Background(), "join", r.url, "--name", "ana")
	if code != exitActed {
		t.Fatalf("join exit %d: %s", code, stderr)
	}
	r.cli(context.Background(), "team", "approve", strings.TrimSpace(stdout), "--accounts", "1,2")
	for _, args := range [][]string{
		{"pull", "--config-dir", r.jail, "--account", "1"},
		{"policy", "--config-dir", r.jail, "--five-hour", "90", "--pool", "team"},
	} {
		if code, _, stderr := r.cli(context.Background(), args...); code != exitActed {
			t.Fatalf("%v exit %d: %s", args, code, stderr)
		}
	}
	if err := r.coordinatorQuota.Update(context.Background(), func(c *quota.Cache) error {
		c.Record(1, usageOf(10), nil, time.Now())
		c.Record(2, usageOf(20), nil, time.Now())
		c.RecordPlan(1, "canceled", time.Now())

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var journal bytes.Buffer
	go func() {
		defer close(done)
		var stdout bytes.Buffer
		runWith(ctx, []string{"pull", "--watch"}, &stdout, &journal, deps{secrets: r.secrets, keyringRetry: 20 * time.Millisecond, quota: ForbiddenUsageReader{t}, sessions: r.sessions})
	}()
	defer func() { cancel(); <-done }()
	waitFor(t, "the folder to leave account 1", func() bool { return holds(r.jail, cliToken("sk-ant-oat01-", "b")) })
	waitFor(t, "the folder map to name account 2", func() bool { return r.folders(t)[r.jail] == 2 })
	cancel()
	<-done
	if !strings.Contains(journal.String(), `"reason":"`+strategy.ReasonPlanEnded+`"`) {
		t.Errorf("the journal does not say why the folder moved:\n%s", journal.String())
	}
}

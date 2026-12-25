package strategy

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

func endsIn(c Candidate, in time.Duration) Candidate {
	c.EndsAt = now.Add(in)

	return c
}

func ended(c Candidate) Candidate {
	c.Ended = true

	return c
}

// What an account has not used is lost at its weekly reset or with its plan,
// whichever comes first.
func TestDecideSpendsFirstThePlanThatEndsFirst(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90}
	over := acct(1, reading(95, 5))
	day := 24 * time.Hour
	roomy := acct(2, weeklyReset(reading(0, 10), 5*day))
	tighter := acct(3, weeklyReset(reading(0, 50), 5*day))

	for _, c := range []struct {
		name  string
		three Candidate
		want  int
	}{
		{"without-a-date-the-roomier-one", tighter, 2},
		{"the-plan-ending-tomorrow", endsIn(tighter, day), 3},
		{"a-date-after-the-reset-changes-nothing", endsIn(tighter, 6*day), 2},
		{"nor-does-one-months-away", endsIn(acct(3, weeklyReset(reading(0, 0), 5*day)), 60*day), 3},
		{"a-date-that-passed-changes-nothing", endsIn(tighter, -time.Hour), 2},
		{"this-very-instant-has-passed", endsIn(tighter, 0), 2},
		{"without-a-weekly-window-too", endsIn(acct(3, reading(50, -1)), day), 3},
		{"minutes-to-the-end-do-not-win-alone", endsIn(acct(3, weeklyReset(reading(0, 89.9), 5*day)), time.Minute), 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Decide(policy, 1, []Candidate{over, roomy, c.three}, now, time.Time{})
			if !got.Swap || got.To != c.want {
				t.Errorf("Decide = %+v, want a swap to %d", got, c.want)
			}
		})
	}
}

func TestDecideLeavesAnEndedPlan(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90}
	pooled := policy
	pooled.Pool = []int{1, 3}
	allowed := policy
	allowed.AllowExtraUsage = true
	stale := reading(10, 10)
	stale.ReadAt = now.Add(-time.Hour)
	moved := func(to int) Decision { return Decision{Swap: true, To: to, Reason: ReasonPlanEnded} }
	stuck := Decision{Exhausted: true, Reason: ReasonPlanEnded}
	heldBack := Decision{Exhausted: true, Reason: ReasonPlanEnded, Held: HeldExtraUsage}
	billable := acct(2, extra(reading(0, 0), quota.ExtraOn))

	for _, c := range []struct {
		name     string
		policy   Policy
		accounts []Candidate
		lastSwap time.Time
		want     Decision
	}{
		{"at-once-though-far-under", policy, []Candidate{ended(acct(1, reading(0, 0))), acct(2, reading(80, 80))}, time.Time{}, moved(2)},
		{"never-read", policy, []Candidate{ended(acct(1, nil)), acct(2, reading(0, 0))}, time.Time{}, moved(2)},
		{"read-long-ago", policy, []Candidate{ended(acct(1, stale)), acct(2, reading(0, 0))}, time.Time{}, moved(2)},
		{"under-a-policy-that-watches-nothing", Policy{Pool: []int{1, 2}}, []Candidate{ended(acct(1, nil)), acct(2, reading(0, 0))}, time.Time{}, moved(2)},
		{"never-to-another-ended-one", policy, []Candidate{ended(acct(1, nil)), ended(acct(2, reading(0, 0))), acct(3, reading(80, 80))}, time.Time{}, moved(3)},
		{"nowhere-to-go", policy, []Candidate{ended(acct(1, nil)), ended(acct(2, reading(0, 0)))}, time.Time{}, stuck},
		{"not-to-one-at-its-threshold", policy, []Candidate{ended(acct(1, nil)), acct(2, reading(90, 0))}, time.Time{}, stuck},
		{"not-to-one-with-no-fresh-reading", policy, []Candidate{ended(acct(1, nil)), acct(2, stale)}, time.Time{}, stuck},
		{"the-cooldown-holds", policy, []Candidate{ended(acct(1, nil)), acct(2, reading(0, 0))}, now.Add(-time.Minute), Decision{Reason: ReasonCooldown}},
		{"after-the-cooldown", policy, []Candidate{ended(acct(1, nil)), acct(2, reading(0, 0))}, now.Add(-Cooldown), moved(2)},
		{"extra-usage-holds", policy, []Candidate{ended(acct(1, nil)), billable}, time.Time{}, heldBack},
		{"extra-usage-allowed", allowed, []Candidate{ended(acct(1, nil)), billable}, time.Time{}, moved(2)},
		{"the-pool-holds", pooled, []Candidate{ended(acct(1, nil)), acct(2, reading(0, 0)), acct(3, reading(80, 80))}, time.Time{}, moved(3)},
		{
			"the-plan-holds", policy,
			[]Candidate{ended(onPlan(1, nil, "max/20x")), onPlan(2, reading(0, 0), "pro/"), onPlan(3, reading(80, 80), "max/20x")},
			time.Time{}, moved(3),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Decide(c.policy, 1, c.accounts, now, c.lastSwap); got != c.want {
				t.Errorf("Decide = %+v\n          want %+v", got, c.want)
			}
		})
	}
}

// An account over its threshold does not move its folder to an ended plan,
// however empty that one is.
func TestDecideNeverPicksAnEndedPlan(t *testing.T) {
	got := Decide(Policy{FiveHour: 90}, 1, []Candidate{acct(1, reading(95, 5)), ended(acct(2, reading(0, 0)))}, now, time.Time{})
	if got.Swap || !got.Exhausted {
		t.Errorf("Decide = %+v, want exhausted", got)
	}
}

// A delivery follows the same rule: the ended account the settings name is not
// written while another one has room.
func TestChooseAroundAnEndedPlan(t *testing.T) {
	policy := Policy{FiveHour: 90}
	accounts := []Candidate{ended(acct(1, nil)), acct(2, reading(50, 0)), acct(3, reading(0, 0))}
	if got := Choose(policy, 1, 2, accounts, now); got != (Choice{Account: 2, Reason: ReasonKept}) {
		t.Errorf("Choose = %+v, want account 2 kept", got)
	}
	if got := Choose(policy, 1, 0, accounts, now); got != (Choice{Account: 3, Reason: ReasonPlanEnded}) {
		t.Errorf("Choose = %+v, want account 3", got)
	}
	accounts = []Candidate{acct(1, reading(95, 0)), ended(acct(2, reading(0, 0))), acct(3, reading(50, 0))}
	if got := Choose(policy, 1, 2, accounts, now); got.Account != 3 {
		t.Errorf("Choose = %+v: the folder was kept on an ended plan", got)
	}
}

func TestPlacementKeepsPlanEnds(t *testing.T) {
	s := &PlacementStore{Path: filepath.Join(t.TempDir(), "placement.json")}
	at := now.Add(48 * time.Hour)
	if err := s.Update(context.Background(), func(f *PlacementFile) error {
		f.SetPlanEnd(AccountRef{Ref: "3", Email: "c@example.invalid"}, at)
		f.SetPlanEnd(AccountRef{Ref: "2", AccountUUID: "u2"}, at)
		f.SetPlanEnd(AccountRef{Ref: "2", AccountUUID: "u2"}, at.Add(time.Hour)) // replaces
		f.SetPlanEnd(AccountRef{Ref: "3"}, time.Time{})                          // drops

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	file, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.PlanEnds) != 1 {
		t.Fatalf("plan ends = %+v, want one", file.PlanEnds)
	}
	got, ok := file.PlanEnd("2", "u2", "any@example.invalid")
	if !ok || !got.Equal(at.Add(time.Hour)) {
		t.Errorf("account 2's plan ends %v, %v", got, ok)
	}
	if _, ok := file.PlanEnd("2", "someone-else", ""); ok {
		t.Error("the slot's next account inherited the date")
	}
	if _, ok := file.PlanEnd("3", "", "c@example.invalid"); ok {
		t.Error("a cleared date is still there")
	}
}

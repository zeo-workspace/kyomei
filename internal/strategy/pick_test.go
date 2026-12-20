package strategy

import (
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

func extra(r *quota.Reading, state quota.ExtraState) *quota.Reading {
	r.ExtraState = state

	return r
}

// weeklyReset moves r's weekly reset to in from now.
func weeklyReset(r *quota.Reading, in time.Duration) *quota.Reading {
	r.Window("seven_day").ResetsAt = now.Add(in)

	return r
}

func TestDecideLeavesOutAccountsThatMayBill(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90}
	allowed := policy
	allowed.AllowExtraUsage = true
	pooled := policy
	pooled.Pool = []int{1, 2}
	over := acct(1, reading(95, 5))
	legacy := extra(reading(0, 0), quota.ExtraUnknown)
	legacy.Extra = &quota.Extra{Used: 1}
	swapTo := func(n int) Decision {
		return Decision{Swap: true, To: n, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95}
	}
	held := Decision{Exhausted: true, Reason: ReasonExhausted, Window: quota.FiveHour, Percent: 95, Held: HeldExtraUsage}

	for _, c := range []struct {
		name     string
		policy   Policy
		accounts []Candidate
		want     Decision
	}{
		{"on-is-passed-over-for-a-fuller-one", policy, []Candidate{over, acct(2, extra(reading(0, 0), quota.ExtraOn)), acct(3, reading(70, 70))}, swapTo(3)},
		{"unknown-is-passed-over-too", policy, []Candidate{over, acct(2, extra(reading(0, 0), quota.ExtraUnknown)), acct(3, reading(70, 70))}, swapTo(3)},
		{"only-billable-ones-left-stops-and-says-why", policy, []Candidate{over, acct(2, extra(reading(0, 0), quota.ExtraOn))}, held},
		{"an-old-reading-with-amounts-was-on", policy, []Candidate{over, acct(2, legacy)}, held},
		{"a-pool-does-not-lift-it", pooled, []Candidate{over, acct(2, extra(reading(0, 0), quota.ExtraOn))}, held},
		{"the-policy-can-allow-it", allowed, []Candidate{over, acct(2, extra(reading(0, 0), quota.ExtraOn))}, swapTo(2)},
		{
			"a-full-billable-one-is-not-the-reason", policy,
			[]Candidate{over, acct(2, extra(reading(95, 0), quota.ExtraOn))},
			Decision{Exhausted: true, Reason: ReasonExhausted, Window: quota.FiveHour, Percent: 95},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Decide(c.policy, 1, c.accounts, now, time.Time{}); got != c.want {
				t.Errorf("Decide = %+v\n          want %+v", got, c.want)
			}
		})
	}
}

func TestDecideSpendsFirstWhatResetsFirst(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90}
	over := acct(1, reading(95, 5))
	day := 24 * time.Hour

	for _, c := range []struct {
		name     string
		policy   Policy
		accounts []Candidate
		want     int
	}{
		{"the-week-ending-tomorrow-beats-more-room", policy, []Candidate{over, acct(2, weeklyReset(reading(0, 10), 6*day)), acct(3, weeklyReset(reading(0, 50), day))}, 3},
		{"a-sliver-of-room-does-not", policy, []Candidate{over, acct(2, weeklyReset(reading(0, 10), 3*day)), acct(3, weeklyReset(reading(80, 10), day))}, 2},
		{"minutes-to-a-reset-do-not-win-alone", policy, []Candidate{over, acct(2, weeklyReset(reading(0, 0), 20*time.Hour)), acct(3, weeklyReset(reading(0, 88), time.Minute))}, 2},
		{"without-a-five-hour-window", policy, []Candidate{acct(1, reading(-1, 95)), acct(2, weeklyReset(reading(-1, 10), 6*day)), acct(3, weeklyReset(reading(-1, 40), day))}, 3},
		{"no-weekly-window-has-its-week-ahead", policy, []Candidate{over, acct(2, reading(0, -1)), acct(3, weeklyReset(reading(0, 30), day))}, 3},
		{"a-past-reset-is-a-new-week", policy, []Candidate{over, acct(2, weeklyReset(reading(0, 0), -time.Minute)), acct(3, weeklyReset(reading(0, 30), day))}, 3},
		{"no-week-left-loses-even-unwatched", Policy{FiveHour: 90}, []Candidate{over, acct(2, weeklyReset(reading(0, 100), time.Hour)), acct(3, weeklyReset(reading(60, 50), 6*day))}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Decide(c.policy, 1, c.accounts, now, time.Time{})
			if !got.Swap || got.To != c.want {
				t.Errorf("Decide = %+v, want a swap to %d", got, c.want)
			}
		})
	}
}

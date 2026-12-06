package strategy

import (
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// What a delivery writes when the directory has a policy: every row is a case
// Choose's doc names.
func TestChooseDecidesADeliveryLikeATickWithoutTheCooldown(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90}
	stale := reading(95, 10)
	stale.ReadAt = now.Add(-time.Hour)

	cases := []struct {
		name     string
		policy   Policy
		asked    int
		current  int
		accounts []Candidate
		want     Choice
	}{
		{
			name: "the-asked-account-is-under", policy: policy, asked: 1, current: 3,
			accounts: []Candidate{acct(1, reading(50, 50)), acct(3, reading(0, 0))},
			want:     Choice{Account: 1},
		},
		{
			name: "the-asked-account-was-never-read", policy: policy, asked: 1, current: 3,
			accounts: []Candidate{acct(1, nil), acct(3, reading(0, 0))},
			want:     Choice{Account: 1},
		},
		{
			name: "a-stale-reading-redirects-nothing", policy: policy, asked: 1, current: 3,
			accounts: []Candidate{acct(1, stale), acct(3, reading(0, 0))},
			want:     Choice{Account: 1},
		},
		{
			// The measured defect: the settings name 1, the swap moved the
			// directory to 3 a minute ago, an agent starts.
			name: "over-and-the-directory-sits-on-a-healthy-account", policy: policy, asked: 1, current: 3,
			accounts: []Candidate{acct(1, reading(10, 91)), acct(2, reading(0, 1)), acct(3, reading(0, 81))},
			want:     Choice{Account: 3, Reason: ReasonKept, Window: "seven_day", Percent: 91},
		},
		{
			name: "over-and-the-account-it-sits-on-is-over-too", policy: policy, asked: 1, current: 3,
			accounts: []Candidate{acct(1, reading(10, 91)), acct(2, reading(0, 1)), acct(3, reading(0, 95))},
			want:     Choice{Account: 2, Reason: ReasonOver, Window: "seven_day", Percent: 91},
		},
		{
			name: "over-on-a-first-delivery", policy: policy, asked: 1, current: 0,
			accounts: []Candidate{acct(1, reading(95, 10)), acct(2, reading(0, 1))},
			want:     Choice{Account: 2, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "over-while-already-on-the-asked-account", policy: policy, asked: 1, current: 1,
			accounts: []Candidate{acct(1, reading(95, 10)), acct(2, reading(0, 1))},
			want:     Choice{Account: 2, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "over-and-nothing-has-the-room", policy: policy, asked: 1, current: 0,
			accounts: []Candidate{acct(1, reading(95, 10)), acct(2, reading(93, 1))},
			want:     Choice{Account: 1, Reason: ReasonExhausted, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "the-account-it-sits-on-left-the-pool", policy: Policy{Weekly: 90, Pool: []int{1, 2}}, asked: 1, current: 3,
			accounts: []Candidate{acct(1, reading(0, 91)), acct(2, reading(0, 1)), acct(3, reading(0, 5))},
			want:     Choice{Account: 2, Reason: ReasonOver, Window: "seven_day", Percent: 91},
		},
		{
			name: "the-account-it-sits-on-is-quarantined", policy: policy, asked: 1, current: 3,
			accounts: []Candidate{acct(1, reading(0, 91)), acct(2, reading(0, 40)), {Account: 3, Reading: reading(0, 5)}},
			want:     Choice{Account: 2, Reason: ReasonOver, Window: "seven_day", Percent: 91},
		},
		{
			name: "a-policy-that-watches-nothing", policy: Policy{}, asked: 1, current: 3,
			accounts: []Candidate{acct(1, reading(99, 99)), acct(3, reading(0, 0))},
			want:     Choice{Account: 1},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Choose(c.policy, c.asked, c.current, c.accounts, now); got != c.want {
				t.Errorf("Choose = %+v, want %+v", got, c.want)
			}
		})
	}
}

// A delivery right after a swap is the case the cooldown must not hide: with
// it, Decide would answer "cooldown" and the delivery would undo the swap.
func TestChooseIgnoresTheCooldownASwapJustStarted(t *testing.T) {
	policy := Policy{Weekly: 90}
	accounts := []Candidate{acct(1, reading(0, 91)), acct(3, reading(0, 20))}
	if d := Decide(policy, 1, accounts, now, now.Add(-time.Minute)); d.Reason != ReasonCooldown {
		t.Fatalf("Decide = %+v: the premise is a swap one minute ago", d)
	}
	if got := Choose(policy, 1, 3, accounts, now); got.Account != 3 || got.Reason != ReasonKept {
		t.Errorf("Choose = %+v, want the directory kept on 3", got)
	}
}

func onPlan(n int, r *quota.Reading, plan string) Candidate {
	return Candidate{Account: n, Reading: r, Eligible: true, Plan: plan}
}

// Without a pool a directory moves only within its plan; a pool is taken as
// written; an unknown plan excludes nothing.
func TestDecideKeepsADirectoryOnItsPlanUnlessAPoolNamesTheAccounts(t *testing.T) {
	over := reading(95, 10)
	cases := []struct {
		name     string
		policy   Policy
		accounts []Candidate
		want     Decision
	}{
		{
			name: "another-plan-is-not-a-target", policy: Policy{FiveHour: 90},
			accounts: []Candidate{onPlan(1, over, "max/20x"), onPlan(2, reading(0, 0), "pro/default")},
			want:     Decision{Exhausted: true, Reason: ReasonExhausted, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "the-same-plan-is", policy: Policy{FiveHour: 90},
			accounts: []Candidate{onPlan(1, over, "max/20x"), onPlan(2, reading(0, 0), "pro/default"), onPlan(3, reading(40, 0), "max/20x")},
			want:     Decision{Swap: true, To: 3, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "a-pool-names-another-plan-on-purpose", policy: Policy{FiveHour: 90, Pool: []int{1, 2}},
			accounts: []Candidate{onPlan(1, over, "max/20x"), onPlan(2, reading(0, 0), "pro/default")},
			want:     Decision{Swap: true, To: 2, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "an-unknown-plan-excludes-nothing", policy: Policy{FiveHour: 90},
			accounts: []Candidate{onPlan(1, over, "max/20x"), onPlan(2, reading(0, 0), "")},
			want:     Decision{Swap: true, To: 2, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Decide(c.policy, 1, c.accounts, now, time.Time{}); got != c.want {
				t.Errorf("Decide = %+v, want %+v", got, c.want)
			}
		})
	}
}

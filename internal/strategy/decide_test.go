package strategy

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

var now = time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)

func reading(fiveHour, weekly float64, extra ...quota.Window) *quota.Reading {
	r := &quota.Reading{ReadAt: now.Add(-time.Minute), ExtraState: quota.ExtraOff}
	if fiveHour >= 0 {
		r.Windows = append(r.Windows, quota.Window{Name: quota.FiveHour, Percent: fiveHour, ResetsAt: now.Add(2 * time.Hour)})
	}
	if weekly >= 0 {
		r.Windows = append(r.Windows, quota.Window{Name: "seven_day", Percent: weekly, ResetsAt: now.Add(72 * time.Hour)})
	}
	r.Windows = append(r.Windows, extra...)

	return r
}

func acct(n int, r *quota.Reading) Candidate {
	return Candidate{Account: n, Reading: r, Eligible: true}
}

// The single table of the package's doc: every reason Decide can give.
func TestDecide(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90, Models: map[string]float64{"opus": 85}}
	stale := reading(95, 10)
	stale.ReadAt = now.Add(-time.Hour)
	opus := func(p float64) quota.Window { return quota.Window{Name: "seven_day_opus", Percent: p} }
	fable := func(p float64) quota.Window { return quota.Window{Name: "model:Fable", Percent: p} }

	cases := []struct {
		name     string
		policy   Policy
		current  int
		accounts []Candidate
		lastSwap time.Time
		want     Decision
	}{
		{
			name: "under-every-threshold", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(50, 50)), acct(2, reading(0, 0))},
			want:     Decision{Reason: ReasonUnder},
		},
		{
			name: "no-reading-of-the-current-account", policy: policy, current: 1,
			accounts: []Candidate{acct(1, nil), acct(2, reading(0, 0))},
			want:     Decision{Reason: ReasonUnknown},
		},
		{
			name: "a-stale-reading-decides-nothing", policy: policy, current: 1,
			accounts: []Candidate{acct(1, stale), acct(2, reading(0, 0))},
			want:     Decision{Reason: ReasonUnknown},
		},
		{
			name: "five-hour-over-swaps-to-the-most-headroom", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(91, 20)), acct(2, reading(40, 30)), acct(3, reading(10, 60))},
			want:     Decision{Swap: true, To: 2, Reason: ReasonOver, Window: quota.FiveHour, Percent: 91},
		},
		{
			name: "weekly-over-swaps", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(5, 95)), acct(3, reading(10, 20))},
			want:     Decision{Swap: true, To: 3, Reason: ReasonOver, Window: "seven_day", Percent: 95},
		},
		{
			name: "a-model-window-over-swaps", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(5, 5, opus(86))), acct(2, reading(10, 10, opus(10)))},
			want:     Decision{Swap: true, To: 2, Reason: ReasonOver, Window: "seven_day_opus", Percent: 86},
		},
		{
			name: "a-model-matched-by-display-name", policy: Policy{Models: map[string]float64{"fable": 50}}, current: 1,
			accounts: []Candidate{acct(1, reading(5, 5, fable(60))), acct(2, reading(5, 5, fable(5)))},
			want:     Decision{Swap: true, To: 2, Reason: ReasonOver, Window: "model:Fable", Percent: 60},
		},
		{
			name: "an-idle-five-hour-window-counts-as-zero", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(-1, 95)), acct(2, reading(-1, 30))},
			want:     Decision{Swap: true, To: 2, Reason: ReasonOver, Window: "seven_day", Percent: 95},
		},
		{
			name: "within-the-cooldown", policy: policy, current: 1, lastSwap: now.Add(-2 * time.Minute),
			accounts: []Candidate{acct(1, reading(95, 5)), acct(2, reading(0, 0))},
			want:     Decision{Reason: ReasonCooldown, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "every-other-account-over-is-exhausted", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(95, 5)), acct(2, reading(92, 5)), acct(3, reading(5, 99))},
			want:     Decision{Exhausted: true, Reason: ReasonExhausted, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "the-margin-keeps-a-barely-better-account-out", policy: policy, current: 1,
			accounts: []Candidate{acct(1, reading(91, 5)), acct(2, reading(85, 5))},
			want:     Decision{Exhausted: true, Reason: ReasonExhausted, Window: quota.FiveHour, Percent: 91},
		},
		{
			name: "outside-the-pool-ineligible-or-unread-is-never-chosen", current: 1,
			policy: Policy{FiveHour: 90, Pool: []int{1, 2, 3, 4}},
			accounts: []Candidate{
				acct(1, reading(95, 5)),
				{Account: 2, Reading: reading(0, 0), Eligible: false},
				acct(3, nil),
				acct(5, reading(0, 0)),
				acct(4, reading(30, 5)),
			},
			want: Decision{Swap: true, To: 4, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "a-tie-goes-to-the-earliest-five-hour-reset", policy: policy, current: 1,
			accounts: []Candidate{
				acct(1, reading(95, 5)),
				acct(2, &quota.Reading{ReadAt: now, ExtraState: quota.ExtraOff, Windows: []quota.Window{{Name: quota.FiveHour, Percent: 20, ResetsAt: now.Add(4 * time.Hour)}}}),
				acct(3, &quota.Reading{ReadAt: now, ExtraState: quota.ExtraOff, Windows: []quota.Window{{Name: quota.FiveHour, Percent: 20, ResetsAt: now.Add(time.Hour)}}}),
			},
			want: Decision{Swap: true, To: 3, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
		{
			name: "no-threshold-set-never-swaps", policy: Policy{}, current: 1,
			accounts: []Candidate{acct(1, reading(100, 100)), acct(2, reading(0, 0))},
			want:     Decision{Reason: ReasonUnder},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Decide(c.policy, c.current, c.accounts, now, c.lastSwap)
			if got != c.want {
				t.Errorf("Decide = %+v\n          want %+v", got, c.want)
			}
		})
	}
}

func TestThePolicyStoreKeepsPoliciesAndTheirState(t *testing.T) {
	store := &PolicyStore{Path: filepath.Join(t.TempDir(), "policy.json")}
	ctx := context.Background()
	err := store.Update(ctx, func(f *PolicyFile) error {
		f.Set("/p/claude", Policy{FiveHour: 90, Models: map[string]float64{"opus": 80}})

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = store.Update(ctx, func(f *PolicyFile) error {
		entry := f.Dirs["/p/claude"]
		entry.LastSwapAt = now

		f.Dirs["/p/claude"] = entry

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	got := file.Dirs["/p/claude"]
	if got.Policy.FiveHour != 90 || got.Policy.Models["opus"] != 80 || !got.LastSwapAt.Equal(now) {
		t.Errorf("entry = %+v", got)
	}
	// Setting a policy again keeps the dir's state.
	_ = store.Update(ctx, func(f *PolicyFile) error {
		f.Set("/p/claude", Policy{Weekly: 80})

		return nil
	})
	file, _ = store.Read()
	if got := file.Dirs["/p/claude"]; got.Policy.FiveHour != 0 || got.Policy.Weekly != 80 || !got.LastSwapAt.Equal(now) {
		t.Errorf("after a second Set = %+v", got)
	}
}

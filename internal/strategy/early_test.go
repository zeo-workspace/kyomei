package strategy

import (
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// fillingAt is r with its 5 h window gaining perHour points an hour.
func fillingAt(r *quota.Reading, perHour float64) *quota.Reading {
	r.Window(quota.FiveHour).PerHour = perHour

	return r
}

func TestDecideMovesEarlyWhenAWindowIsAboutToFill(t *testing.T) {
	plain := Policy{FiveHour: 90}
	early := plain
	early.Early = true
	weeklyOnly := Policy{Weekly: 90, Early: true}
	// The reading is a minute old: 70 % at 180 an hour is 103 % in ten minutes.
	fast := acct(1, fillingAt(reading(70, 5), 180))
	moved := Decision{Swap: true, To: 2, Reason: ReasonEarly, Window: quota.FiveHour, Percent: 70}
	stays := Decision{Reason: ReasonUnder}

	for _, c := range []struct {
		name     string
		policy   Policy
		accounts []Candidate
		lastSwap time.Time
		want     Decision
	}{
		{"moves", early, []Candidate{fast, acct(2, reading(0, 0))}, time.Time{}, moved},
		{"only-when-asked-for", plain, []Candidate{fast, acct(2, reading(0, 0))}, time.Time{}, stays},
		{"not-on-an-unwatched-window", weeklyOnly, []Candidate{fast, acct(2, reading(0, 0))}, time.Time{}, stays},
		{"not-when-it-lasts-longer", early, []Candidate{acct(1, fillingAt(reading(70, 5), 100)), acct(2, reading(0, 0))}, time.Time{}, stays},
		{"nowhere-to-go-is-not-exhausted", early, []Candidate{fast, acct(2, reading(65, 0))}, time.Time{}, stays},
		{"never-to-one-about-to-fill-too", early, []Candidate{fast, acct(2, fillingAt(reading(50, 0), 400))}, time.Time{}, stays},
		{
			"the-cooldown-still-holds", early, []Candidate{fast, acct(2, reading(0, 0))}, now.Add(-time.Minute),
			Decision{Reason: ReasonCooldown, Window: quota.FiveHour, Percent: 70},
		},
		{
			"at-the-threshold-it-is-an-ordinary-swap", early, []Candidate{acct(1, fillingAt(reading(95, 5), 180)), acct(2, reading(0, 0))}, time.Time{},
			Decision{Swap: true, To: 2, Reason: ReasonOver, Window: quota.FiveHour, Percent: 95},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Decide(c.policy, 1, c.accounts, now, c.lastSwap); got != c.want {
				t.Errorf("Decide = %+v\n          want %+v", got, c.want)
			}
		})
	}
}

// A delivery right after an early swap must not put the folder back.
func TestChooseKeepsAFolderAnEarlySwapMoved(t *testing.T) {
	policy := Policy{FiveHour: 90, Early: true}
	accounts := []Candidate{acct(1, fillingAt(reading(70, 5), 180)), acct(2, reading(0, 0))}
	if got := Choose(policy, 1, 2, accounts, now); got.Account != 2 || got.Reason != ReasonKept {
		t.Errorf("Choose = %+v, want account 2 kept", got)
	}
	if got := Choose(policy, 1, 0, accounts, now); got.Account != 2 || got.Reason != ReasonEarly {
		t.Errorf("Choose = %+v, want account 2, early", got)
	}
}

func TestDecideSpreadsLiveSessions(t *testing.T) {
	policy := Policy{FiveHour: 90, Weekly: 90}
	with := func(c Candidate, sessions int) Candidate {
		c.Sessions = sessions

		return c
	}
	over := acct(1, reading(95, 5))
	for _, c := range []struct {
		name string
		two  Candidate
		want int
	}{
		{"the-roomier-account-while-idle", acct(2, reading(0, 0)), 2},
		{"the-other-once-it-carries-sessions", with(acct(2, reading(0, 0)), 2), 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Decide(policy, 1, []Candidate{over, c.two, acct(3, reading(30, 30))}, now, time.Time{})
			if !got.Swap || got.To != c.want {
				t.Errorf("Decide = %+v, want a swap to %d", got, c.want)
			}
		})
	}
}

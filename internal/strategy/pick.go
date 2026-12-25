package strategy

import (
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// HeldExtraUsage is Decision.Held when an account had the room and was left
// out because paid extra usage is on there, or not known to be off.
const HeldExtraUsage = "extra-usage"

const weekly = "seven_day"

// soonest is the least time that rate divides by: without a floor, an account
// minutes from its reset would win with a sliver of room.
const soonest = time.Hour

// pick is the account a directory over its threshold moves to, among those on
// the plan and in the pool that are freshly read, under every threshold and at
// least Margin better than the current one: the one that would lose the most
// quota to its weekly reset or its plan's end (rate) for each session it would
// carry, then the one whose 5 h window starts over first. held is true when
// the only accounts with room may bill extra usage.
func (p Policy) pick(current int, plan string, ceiling float64, accounts []Candidate, now time.Time) (best Candidate, found, held bool) {
	bestRate := 0.0
	for _, c := range accounts {
		if c.Account == current || !c.Eligible || c.Ended || !p.inPool(c.Account) || !fresh(c.Reading, now) {
			continue
		}
		if len(p.Pool) == 0 && plan != "" && c.Plan != "" && c.Plan != plan {
			continue
		}
		if p.leaving(c.Reading, now) || p.score(c.Reading) > ceiling {
			continue
		}
		if !p.AllowExtraUsage && c.Reading.ExtraUsage() != quota.ExtraOff {
			held = true

			continue
		}
		// Sessions share the account's room, and several at once on one account
		// is also the pattern reported before bans (ROADMAP 4.2).
		rate := p.rate(c, now) / float64(1+max(c.Sessions, 0))
		if !found || rate > bestRate || (rate == bestRate && earlierReset(c.Reading, best.Reading)) {
			best, bestRate, found = c, rate, true
		}
	}

	return best, found, held && !found
}

// rate is the room an account has per hour left to its weekly reset, or to the
// end of its plan (losesIn): what is not used by then is lost. A weekly window
// that is absent, or whose reset is unknown or past, has its whole week ahead.
func (p Policy) rate(c Candidate, now time.Time) float64 {
	left := quota.Window{Name: weekly}.Length()
	if w := c.Reading.Window(weekly); w != nil {
		if until := w.ResetsAt.Sub(now); !w.ResetsAt.IsZero() && until > 0 {
			left = until
		}
	}

	return p.room(c.Reading) / max(c.losesIn(left, now), soonest).Hours()
}

// room is the least distance from a watched window's use to its threshold. The
// weekly window counts up to 100 even unwatched: an account with none of its
// week left has no room, whatever the policy watches.
func (p Policy) room(r *quota.Reading) float64 {
	room := 100.0
	for _, threshold := range []float64{p.FiveHour, p.Weekly} {
		if threshold > 0 {
			room = min(room, threshold)
		}
	}
	for _, w := range r.Windows {
		threshold := p.threshold(w.Name)
		if threshold == 0 && w.Name == weekly {
			threshold = 100
		}
		if threshold > 0 {
			room = min(room, threshold-w.Percent)
		}
	}

	return max(room, 0)
}

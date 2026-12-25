package strategy

import (
	"math"
	"slices"
	"strings"
	"time"
)

// PlanEnd is the operator's date for an account: when its plan stops working.
type PlanEnd struct {
	AccountRef
	EndsAt time.Time `json:"endsAt"`
}

// SetPlanEnd records when ref's plan ends; the zero time drops the date.
func (f *PlacementFile) SetPlanEnd(ref AccountRef, at time.Time) {
	f.PlanEnds = slices.DeleteFunc(f.PlanEnds, func(e PlanEnd) bool { return e.Ref == ref.Ref })
	if at.IsZero() {
		return
	}
	f.PlanEnds = append(f.PlanEnds, PlanEnd{ref, at})
	slices.SortFunc(f.PlanEnds, func(a, b PlanEnd) int { return strings.Compare(a.Ref, b.Ref) })
}

// PlanEnd is the date recorded for the account ref names now: a slot that
// holds another account since does not have the first one's.
func (f *PlacementFile) PlanEnd(ref, uuid, email string) (time.Time, bool) {
	for _, e := range f.PlanEnds {
		if e.Ref == ref && e.Identifies(uuid, email) {
			return e.EndsAt, true
		}
	}

	return time.Time{}, false
}

// leaveEnded decides for a directory whose account's plan ended. Nothing it
// had left counts, so neither a reading of it nor the margin over it is asked
// for; what the directory may move to is pick's to say, as in any swap.
func (p Policy) leaveEnded(mine Candidate, accounts []Candidate, now, lastSwap time.Time) Decision {
	if cooling(lastSwap, now) {
		return Decision{Reason: ReasonCooldown}
	}
	best, found, held := p.pick(mine.Account, mine.Plan, math.Inf(1), accounts, now)
	if found {
		return Decision{Swap: true, To: best.Account, Reason: ReasonPlanEnded}
	}
	stuck := Decision{Exhausted: true, Reason: ReasonPlanEnded}
	if held {
		stuck.Held = HeldExtraUsage
	}

	return stuck
}

// losesIn is how long an account keeps what it has not used: until its weekly
// reset, which left counts down to, or until its plan ends if that is sooner.
// A date that has passed says nothing: the plan may have been renewed.
func (c Candidate) losesIn(left time.Duration, now time.Time) time.Duration {
	if until := c.EndsAt.Sub(now); !c.EndsAt.IsZero() && until > 0 {
		return min(left, until)
	}

	return left
}

package strategy

import (
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// Policy is when a config directory's account is swapped for another: a
// threshold in percent per window, 0 leaving that window unwatched. Models
// keys name a model's weekly window -- "opus" matches seven_day_opus, "Fable"
// matches the `limits` entry named Fable -- case-insensitively. Pool lists the
// account numbers the directory may move to; empty means every account.
type Policy struct {
	FiveHour float64            `json:"fiveHour,omitempty"`
	Weekly   float64            `json:"weekly,omitempty"`
	Models   map[string]float64 `json:"models,omitempty"`
	Pool     []int              `json:"pool,omitempty"`
	// AllowExtraUsage lets the directory move to an account that may bill
	// past its plan. Off, only one read as having extra usage off is chosen.
	AllowExtraUsage bool `json:"allowExtraUsage,omitempty"`
	// Early also moves the directory before the threshold, when a watched
	// window would be full within EarlyLead at the speed it is filling.
	Early bool `json:"early,omitempty"`
}

// Candidate is one vault account as Decide sees it: its last reading (nil
// when never read) and whether it may be delivered at all -- not quarantined,
// not exported.
//
// Plan is the account's subscription and rate-limit tier as one string, ""
// when unknown. Without a pool, Decide moves a directory only to an account
// on the current one's plan: another plan may refuse the model or the context
// size the session is using. A pool names its accounts on purpose and is
// taken as written.
type Candidate struct {
	Account  int
	Reading  *quota.Reading
	Eligible bool
	Plan     string
	// Sessions is how many live Claude Code sessions are on the account.
	Sessions int
	// Out is why Eligible is false (OutDisabled and the others), "" when it is
	// true or the reason is not known here.
	Out string
	// Ended is a plan with nothing left to use: no directory moves to the
	// account, and one on it leaves (plan_end.go). EndsAt is the operator's
	// date for the plan's end, zero when none was given.
	Ended  bool
	EndsAt time.Time
}

// Why an account is not Eligible.
const (
	OutQuarantined = "quarantined"
	OutExported    = "exported"
	OutBehind      = "behind" // a successor renewed it and its login has not arrived
	OutPaused      = "paused"
	OutDisabled    = "disabled"
)

// Why Decide decided what it did.
const (
	ReasonUnder     = "under"     // no watched window is at its threshold
	ReasonUnknown   = "unknown"   // the current account has no fresh reading
	ReasonOver      = "over"      // swapped: a watched window reached its threshold
	ReasonEarly     = "early"     // swapped before the threshold: a window is about to be full
	ReasonCooldown  = "cooldown"  // over, but the directory swapped too recently
	ReasonExhausted = "exhausted" // over, and no other account has the room
	ReasonKept      = "kept"      // Choose: the asked account is over; the directory stays where it is
	// ReasonPlanEnded: the account's plan has nothing left to use. The directory
	// moves, or with Exhausted there is nowhere to move it.
	ReasonPlanEnded = "plan-ended"
)

// Decision is Decide's answer. Window and Percent name the window that is
// over, whenever one is.
type Decision struct {
	Swap      bool
	To        int
	Exhausted bool
	Reason    string
	Window    string
	Percent   float64
	// Held says what kept every account with room out (HeldExtraUsage), ""
	// when none had the room.
	Held string
}

// The decision's constants (hub docs/KYOMEI-QUOTA-SWAP-PROPOSAL.md, Part C).
const (
	// FreshFor is how old a reading may be and still decide anything: three
	// reads at the base cadence.
	FreshFor = 15 * time.Minute
	// Cooldown is the least time between two swaps of one directory.
	Cooldown = 5 * time.Minute
	// Margin is how many points below the current account the chosen one must
	// be, so two accounts near the threshold are not swapped back and forth.
	Margin = 10.0
)

// Decide answers whether the directory on account current should move, and
// where: to the eligible account in the pool whose weekly quota would be lost
// soonest (pick), none of whose watched windows is at its threshold. One on a
// plan that ended moves whatever its policy watches (leaveEnded). A window an
// account's reading lacks counts as 0 % (the endpoint omits an idle 5 h window).
func Decide(p Policy, current int, accounts []Candidate, now, lastSwap time.Time) Decision {
	var mine *quota.Reading
	var plan string
	for _, c := range accounts {
		if c.Account == current {
			if c.Ended {
				return p.leaveEnded(c, accounts, now, lastSwap)
			}
			mine, plan = c.Reading, c.Plan
		}
	}
	if !p.watchesAnything() {
		return Decision{Reason: ReasonUnder}
	}
	if !fresh(mine, now) {
		return Decision{Reason: ReasonUnknown}
	}
	window, percent, over := p.over(mine)
	reason := ReasonOver
	if !over {
		if window, percent, over = p.filling(mine, now); !over {
			return Decision{Reason: ReasonUnder}
		}
		reason = ReasonEarly
	}
	decision := Decision{Window: window, Percent: percent}
	if cooling(lastSwap, now) {
		decision.Reason = ReasonCooldown

		return decision
	}

	ceiling := p.score(mine) - Margin
	best, found, held := p.pick(current, plan, ceiling, accounts, now)
	if !found && reason == ReasonEarly {
		// Not at its threshold: with nowhere better to go it stays, and nobody
		// is told that the accounts ran out.
		return Decision{Reason: ReasonUnder}
	}
	if !found {
		if held {
			decision.Held = HeldExtraUsage
		}
		decision.Exhausted, decision.Reason = true, ReasonExhausted

		return decision
	}
	decision.Swap, decision.To, decision.Reason = true, best.Account, reason

	return decision
}

func cooling(lastSwap, now time.Time) bool {
	return !lastSwap.IsZero() && now.Sub(lastSwap) < Cooldown
}

// Choice is Choose's answer: the account to write, and why it is not the one
// asked for when it is not. Window and Percent name the asked account's
// window that is over; they are empty when its plan ended instead.
type Choice struct {
	Account int
	Reason  string
	Window  string
	Percent float64
}

// Choose answers which account a delivery of asked into a directory under
// policy p should write. current is the account the directory holds now, 0
// when none.
//
// An agent start delivers the account its settings name, every time. Without
// this, a start one minute after an automatic swap put the directory back on
// the account that was over (measured 2026-12-06: delivered 09:20:01, swapped
// 09:20:00). So a delivery is decided like a tick, minus the cooldown -- it is
// not a second swap:
//
//   - asked is under its thresholds, or has no fresh reading: asked. A choice
//     made by hand holds until the account reaches the threshold, and a
//     directory goes back to its settings' account once that one has room
//     again. Use only falls at a window's reset, so the two do not alternate.
//   - asked is over and the directory sits on another account that is
//     eligible, in the pool, freshly read and under: that one (ReasonKept).
//     Staying keeps the running sessions' prompt cache, which no other
//     organization can read.
//   - asked is over otherwise: the account Decide would move to (ReasonOver,
//     ReasonEarly), or asked itself when none has the room (ReasonExhausted).
//   - asked is on a plan that ended (ReasonPlanEnded): as if it were over.
func Choose(p Policy, asked, current int, accounts []Candidate, now time.Time) Choice {
	d := Decide(p, asked, accounts, now, time.Time{})
	if !d.Swap && !d.Exhausted {
		return Choice{Account: asked}
	}
	choice := Choice{Account: asked, Reason: ReasonExhausted, Window: d.Window, Percent: d.Percent}
	if current != 0 && current != asked {
		for _, c := range accounts {
			if c.Account != current || !c.Eligible || c.Ended || !p.inPool(c.Account) || !fresh(c.Reading, now) {
				continue
			}
			if !p.leaving(c.Reading, now) {
				choice.Account, choice.Reason = current, ReasonKept

				return choice
			}
		}
	}
	if d.Swap {
		choice.Account, choice.Reason = d.To, d.Reason
	}

	return choice
}

func (p Policy) watchesAnything() bool {
	if p.FiveHour > 0 || p.Weekly > 0 {
		return true
	}
	for _, threshold := range p.Models {
		if threshold > 0 {
			return true
		}
	}

	return false
}

// threshold is the policy's threshold for window name, 0 when unwatched.
func (p Policy) threshold(name string) float64 {
	switch name {
	case quota.FiveHour:
		return p.FiveHour
	case "seven_day":
		return p.Weekly
	}
	lower := strings.ToLower(name)
	for model, threshold := range p.Models {
		m := strings.ToLower(model)
		if lower == "seven_day_"+m || lower == quota.ModelPrefix+m {
			return threshold
		}
	}

	return 0
}

// over returns the most-used watched window at or past its threshold.
func (p Policy) over(r *quota.Reading) (string, float64, bool) {
	name, percent, found := "", 0.0, false
	for _, w := range r.Windows {
		threshold := p.threshold(w.Name)
		if threshold > 0 && w.Percent >= threshold && (!found || w.Percent > percent) {
			name, percent, found = w.Name, w.Percent, true
		}
	}

	return name, percent, found
}

// score is the highest use among the watched windows.
func (p Policy) score(r *quota.Reading) float64 {
	score := 0.0
	for _, w := range r.Windows {
		if p.threshold(w.Name) > 0 {
			score = max(score, w.Percent)
		}
	}

	return score
}

func (p Policy) inPool(account int) bool {
	return len(p.Pool) == 0 || slices.Contains(p.Pool, account)
}

func fresh(r *quota.Reading, now time.Time) bool {
	return r != nil && now.Sub(r.ReadAt) <= FreshFor
}

// earlierReset answers whether a's 5 h window starts over before b's; a
// reading without one resets "never".
func earlierReset(a, b *quota.Reading) bool {
	ra, rb := fiveHourReset(a), fiveHourReset(b)
	switch {
	case ra.IsZero():
		return false
	case rb.IsZero():
		return true
	default:
		return ra.Before(rb)
	}
}

func fiveHourReset(r *quota.Reading) time.Time {
	if w := r.Window(quota.FiveHour); w != nil {
		return w.ResetsAt
	}

	return time.Time{}
}

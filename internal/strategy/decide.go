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
}

// Candidate is one vault account as Decide sees it: its last reading (nil
// when never read) and whether it may be delivered at all -- not quarantined,
// not exported.
type Candidate struct {
	Account  int
	Reading  *quota.Reading
	Eligible bool
}

// Why Decide decided what it did.
const (
	ReasonUnder     = "under"     // no watched window is at its threshold
	ReasonUnknown   = "unknown"   // the current account has no fresh reading
	ReasonOver      = "over"      // swapped: a watched window reached its threshold
	ReasonCooldown  = "cooldown"  // over, but the directory swapped too recently
	ReasonExhausted = "exhausted" // over, and no other account has the room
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
// where: to the eligible account in the pool with the most headroom -- the
// lowest use across the watched windows -- none of whose watched windows is at
// its threshold. A window an account's reading lacks counts as 0 % (the
// endpoint omits an idle 5 h window).
func Decide(p Policy, current int, accounts []Candidate, now, lastSwap time.Time) Decision {
	var mine *quota.Reading
	for _, c := range accounts {
		if c.Account == current {
			mine = c.Reading
		}
	}
	if !p.watchesAnything() {
		return Decision{Reason: ReasonUnder}
	}
	if !fresh(mine, now) {
		return Decision{Reason: ReasonUnknown}
	}
	window, percent, over := p.over(mine)
	if !over {
		return Decision{Reason: ReasonUnder}
	}
	decision := Decision{Window: window, Percent: percent}
	if !lastSwap.IsZero() && now.Sub(lastSwap) < Cooldown {
		decision.Reason = ReasonCooldown

		return decision
	}

	ceiling := p.score(mine) - Margin
	best, bestScore, found := Candidate{}, 0.0, false
	for _, c := range accounts {
		if c.Account == current || !c.Eligible || !p.inPool(c.Account) || !fresh(c.Reading, now) {
			continue
		}
		if _, _, isOver := p.over(c.Reading); isOver {
			continue
		}
		score := p.score(c.Reading)
		if score > ceiling {
			continue
		}
		if !found || score < bestScore || (score == bestScore && earlierReset(c.Reading, best.Reading)) {
			best, bestScore, found = c, score, true
		}
	}
	if !found {
		decision.Exhausted, decision.Reason = true, ReasonExhausted

		return decision
	}
	decision.Swap, decision.To, decision.Reason = true, best.Account, ReasonOver

	return decision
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

package strategy

import (
	"slices"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// What a forecast says (PoolForecast.State).
const (
	PoolOut     = "out"               // OutAt is when no account has room
	PoolLasts   = "not-within-7-days" // some account has room for as far as it looks
	PoolUnknown = "unknown"           // Reason says why
)

// Why a forecast is unknown (PoolForecast.Reason). PoolNoReading is also why
// one account is left out.
const (
	PoolNoDemand    = "no-demand"        // a window's speed was not measured, so nothing says it lasts
	PoolNoReading   = "no-fresh-reading" // no account was read lately
	PoolNoAccount   = "no-account"       // the automatic swap could use none of them
	PoolPlanUnknown = "plan-unknown"     // several accounts, and nothing says their points are the same size
)

// PoolExclusion is an account a forecast does not count, and why: one of the
// Out reasons, ReasonPlanEnded, PoolNoReading or HeldExtraUsage.
type PoolExclusion struct {
	Account int
	Reason  string
}

// WindowDemand is how many points an hour a pool's accounts gained together
// in one window, between the last two readings of each.
type WindowDemand struct {
	Name    string
	PerHour float64
}

// PoolForecast is when the accounts of one plan are all full. A percent is a
// share of its own plan, so the points of two plans never add up.
type PoolForecast struct {
	Plan     string
	Accounts []int
	Excluded []PoolExclusion
	// Demand holds only what was measured. With one window missing, OutAt is
	// the latest it can be: use of the other can only bring it closer.
	Demand []WindowDemand
	State  string
	Reason string
	// OutAt is when no account has room, and RoomAt when the first one has
	// room again; RoomAt is zero when that is not known.
	OutAt  time.Time
	RoomAt time.Time
}

// ForecastPools forecasts each plan's accounts, in the order the plans come
// in. It counts the accounts the automatic swap could use: allowExtra says
// whether some policy lets it use those that may bill extra usage.
func ForecastPools(accounts []Candidate, allowExtra bool, now time.Time) []PoolForecast {
	pools, members := []PoolForecast{}, map[string][]Candidate{}
	for _, c := range accounts {
		i := slices.IndexFunc(pools, func(f PoolForecast) bool { return f.Plan == c.Plan })
		if i < 0 {
			i = len(pools)
			pools = append(pools, PoolForecast{Plan: c.Plan})
		}
		if why := c.leftOut(allowExtra, now); why != "" {
			pools[i].Excluded = append(pools[i].Excluded, PoolExclusion{c.Account, why})

			continue
		}
		pools[i].Accounts = append(pools[i].Accounts, c.Account)
		members[c.Plan] = append(members[c.Plan], c)
	}
	for i := range pools {
		pools[i].forecast(members[pools[i].Plan], now)
	}

	return pools
}

// leftOut is why the automatic swap could not use the account, "" when it could.
func (c Candidate) leftOut(allowExtra bool, now time.Time) string {
	switch {
	case c.Ended:
		return ReasonPlanEnded
	case !c.Eligible:
		return c.Out
	case !fresh(c.Reading, now):
		return PoolNoReading
	case !allowExtra && c.Reading.ExtraUsage() != quota.ExtraOff:
		return HeldExtraUsage
	}

	return ""
}

func (f *PoolForecast) forecast(members []Candidate, now time.Time) {
	f.State = PoolUnknown
	if len(members) == 0 {
		f.Reason = PoolNoAccount
		if slices.ContainsFunc(f.Excluded, func(e PoolExclusion) bool { return e.Reason == PoolNoReading }) {
			f.Reason = PoolNoReading
		}

		return
	}
	f.Demand = demandOf(members)
	d := newDrain(members, f.Demand, now)
	if _, room := d.next(now); room {
		switch {
		case f.Plan == "" && len(members) > 1:
			f.Reason = PoolPlanUnknown

			return
		case len(f.Demand) == 0:
			f.Reason = PoolNoDemand

			return
		}
	}
	out, found := d.run(now)
	switch {
	case found:
		f.State, f.OutAt, f.RoomAt = PoolOut, out, d.roomAgain(out)
	case len(f.Demand) < len(poolWindows):
		f.Reason = PoolNoDemand
	default:
		f.State = PoolLasts
	}
}

// demandOf adds up the measured speed of the pool's accounts, per window.
func demandOf(members []Candidate) []WindowDemand {
	var demand []WindowDemand
	for _, name := range poolWindows {
		sum := 0.0
		for _, c := range members {
			if w := c.Reading.Window(name); w != nil {
				sum += w.PerHour
			}
		}
		if sum > 0 {
			demand = append(demand, WindowDemand{name, sum})
		}
	}

	return demand
}

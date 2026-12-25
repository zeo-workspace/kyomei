package main

// pool_view.go: the forecast at the end of `kyomei quota`, for the accounts of
// each plan together (strategy.ForecastPools).

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// poolView is one plan's accounts in `quota --json` (after 0.12.0).
type poolView struct {
	Plan *planView `json:"plan,omitempty"`
	// Accounts are the slots counted, Excluded the ones the automatic swap
	// could not use now, each with why.
	Accounts []int              `json:"accounts"`
	Excluded []poolExcludedView `json:"excluded"`
	Demand   []poolDemandView   `json:"demand"`
	// State is "out", "not-within-7-days" or "unknown"; Reason goes with the
	// last. OutAt is when no account has room; RoomAgainAt when the first one
	// has again, absent when that is not known.
	State       string     `json:"state"`
	Reason      string     `json:"reason,omitempty"`
	OutAt       *time.Time `json:"outAt,omitempty"`
	RoomAgainAt *time.Time `json:"roomAgainAt,omitempty"`
}

type poolExcludedView struct {
	Number int    `json:"number"`
	Reason string `json:"reason"`
}

// poolDemandView is how fast the counted accounts used a window together, at
// their last readings. A window not measured is not listed.
type poolDemandView struct {
	Name    string  `json:"name"`
	PerHour float64 `json:"perHour"`
}

// poolViews forecasts every plan's accounts. What stops the forecast goes to
// stderr: the listing it is added to needs less than it does.
func (a *app) poolViews(now time.Time) []poolView {
	views := []poolView{}
	accounts, err := a.keyring.Candidates()
	if err != nil {
		fmt.Fprintln(a.stderr, "kyomei: no forecast for the accounts together:", err)

		return views
	}
	for _, f := range strategy.ForecastPools(accounts, a.extraUsageAllowed(), now) {
		view := poolView{
			Accounts: append([]int{}, f.Accounts...), Excluded: []poolExcludedView{}, Demand: []poolDemandView{},
			State: f.State, Reason: f.Reason, OutAt: timePtr(f.OutAt.UTC()), RoomAgainAt: timePtr(f.RoomAt.UTC()),
		}
		if subscription, tier, known := strings.Cut(f.Plan, "/"); known {
			view.Plan = &planView{Subscription: subscription, Tier: tier}
		}
		for _, e := range f.Excluded {
			view.Excluded = append(view.Excluded, poolExcludedView{e.Account, e.Reason})
		}
		for _, d := range f.Demand {
			view.Demand = append(view.Demand, poolDemandView{d.Name, d.PerHour})
		}
		views = append(views, view)
	}

	return views
}

// extraUsageAllowed is whether some folder's policy lets the automatic swap
// use accounts that may bill extra usage.
func (a *app) extraUsageAllowed() bool {
	policies, err := a.keyring.Policies.Read()
	if err != nil {
		return false
	}
	for _, entry := range policies.Dirs {
		if entry.Policy.AllowExtraUsage {
			return true
		}
	}

	return false
}

// poolReasons says why there is no forecast to a person. A reason that is not
// here is said as it is.
var poolReasons = map[string]string{
	strategy.PoolNoDemand:    "the speed of their use has not been measured",
	strategy.PoolPlanUnknown: "their logins do not say which plan they are on, so their quotas cannot be added up",
}

// poolLeftOut says why an account is not counted, the same way.
var poolLeftOut = map[string]string{
	strategy.PoolNoReading:   "no recent reading",
	strategy.ReasonPlanEnded: "plan ended",
	strategy.OutBehind:       "renewed by a successor",
	strategy.HeldExtraUsage:  "extra usage",
}

// poolLine is one plan's forecast. aliases names the accounts it leaves out.
func poolLine(p poolView, aliases map[int]string, now time.Time) string {
	name := planLabel(p.Plan)
	if name == "" {
		name = "plan not known"
	}
	line := name + ": no account to count"
	if len(p.Accounts) > 0 {
		line = fmt.Sprintf("%s, %s: %s", name, plural(len(p.Accounts), "account"), poolAnswer(p, now))
	}
	if len(p.Excluded) == 0 {
		return line
	}
	out := make([]string, 0, len(p.Excluded))
	for _, e := range p.Excluded {
		who := strconv.Itoa(e.Number)
		if aliases[e.Number] != "" {
			who += " " + aliases[e.Number]
		}
		out = append(out, who+" ("+saidAs(poolLeftOut, e.Reason)+")")
	}

	return line + fmt.Sprintf(" · %d left out: %s", len(out), strings.Join(out, ", "))
}

func poolAnswer(p poolView, now time.Time) string {
	var answer string
	switch {
	case p.State == strategy.PoolLasts:
		return "at this speed, room for 7 days and more"
	case p.State != strategy.PoolOut || p.OutAt == nil:
		return "no forecast, " + saidAs(poolReasons, p.Reason)
	case !p.OutAt.After(now):
		answer = "all full now"
	default:
		answer = "at this speed, all full " + inTime(*p.OutAt, now)
	}
	if p.RoomAgainAt != nil {
		answer += ", room again " + inTime(*p.RoomAgainAt, now)
	}
	// Full now is what was read, whatever the speed.
	if missing := unmeasured(p.Demand); missing != "" && p.OutAt.After(now) {
		answer += "; sooner if the " + missing + " window fills first, its use was not measured"
	}

	return answer
}

// unmeasured is the window whose speed is not among demand, as a person
// knows it; "" when both are there.
func unmeasured(demand []poolDemandView) string {
	for _, name := range []string{quota.FiveHour, "seven_day"} {
		found := false
		for _, d := range demand {
			found = found || d.Name == name
		}
		if !found {
			return windowLabel(name)
		}
	}

	return ""
}

func inTime(at, now time.Time) string {
	return at.Local().Format("Jan 2 15:04") + " (in " + countdown(at.Sub(now)) + ")"
}

func saidAs(words map[string]string, reason string) string {
	if said, ok := words[reason]; ok {
		return said
	}

	return reason
}

func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}

	return fmt.Sprintf("%d %ss", n, thing)
}

func aliasesOf(state *vault.State) map[int]string {
	out := map[int]string{}
	for _, acct := range state.Accounts {
		out[acct.Number] = acct.Alias
	}

	return out
}

package main

// plan_view.go: what `list` and `quota` say of an account's plan -- the date
// the operator gave for its end, and whether Claude says it has ended.

import (
	"fmt"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// planStanding is an account's part of `list --json` and `quota --json` about
// its plan's end (after 0.12.0).
type planStanding struct {
	// PlanEndsAt is the operator's date, passed or not (`kyomei plan-ends`).
	PlanEndsAt *time.Time `json:"planEndsAt,omitempty"`
	// PlanEnded is Claude's own answer: nothing is left to use, no folder is
	// moved to the account and one on it leaves. PlanStatus is the word it
	// answered with, and PlanCheckedAt when; both absent when never asked.
	PlanEnded     bool       `json:"planEnded"`
	PlanStatus    string     `json:"planStatus,omitempty"`
	PlanCheckedAt *time.Time `json:"planCheckedAt,omitempty"`
}

// planStandings is every vault account's, by slot number. An unreadable
// placement file has no dates; `kyomei list` reports it on stderr.
func (a *app) planStandings(state *vault.State, cache *quota.Cache) map[int]planStanding {
	placement, err := a.placement().Read()
	if err != nil {
		placement = &strategy.PlacementFile{}
	}
	out := map[int]planStanding{}
	for _, acct := range state.Accounts {
		usage, _ := cache.Of(acct.Number)
		endsAt, _ := placement.PlanEnd(strconv.Itoa(acct.Number), acct.AccountUUID, acct.Email)
		out[acct.Number] = planStanding{
			PlanEndsAt: timePtr(endsAt), PlanEnded: usage.Plan.Ended(),
			PlanStatus: usage.Plan.Status, PlanCheckedAt: timePtr(usage.Plan.ReadAt),
		}
	}

	return out
}

// planMarks is what `list` appends to an account's status about its plan.
func planMarks(p planStanding, ref string, now time.Time) string {
	marks := ""
	if p.PlanEnded {
		marks += " (plan ended)"
	}
	switch {
	case p.PlanEndsAt == nil:
	case p.PlanEndsAt.After(now):
		marks += " (plan ends " + p.PlanEndsAt.Local().Format(holdTimeLayout) + ")"
	default:
		marks += " (plan date " + planDatePassed(ref) + ")"
	}

	return marks
}

// planLines is the same for `quota`, a line each.
func planLines(p planStanding, ref string, now time.Time) []string {
	var lines []string
	if p.PlanEnded {
		line := "plan ended — Claude says it is " + p.PlanStatus
		if p.PlanCheckedAt != nil {
			line += " (asked " + countdown(now.Sub(*p.PlanCheckedAt)) + " ago)"
		}
		lines = append(lines, line+"; no folder is moved to it, and the automatic swap moves those on it")
	}
	switch {
	case p.PlanEndsAt == nil:
	case p.PlanEndsAt.After(now):
		lines = append(lines, fmt.Sprintf("plan ends %s, in %s, by the date you gave", p.PlanEndsAt.Local().Format(holdTimeLayout), countdown(p.PlanEndsAt.Sub(now))))
	default:
		lines = append(lines, "the date you gave for its plan's end "+planDatePassed(ref))
	}

	return lines
}

// redirectLine says why a delivery wrote another account than the one asked
// for. A window is named unless it was the plan that ended.
func redirectLine(d coordinator.Delivered) string {
	verb := "moved to"
	if d.Redirect.Reason == strategy.ReasonKept {
		verb = "kept on"
	}
	if d.Redirect.Window == "" {
		return fmt.Sprintf("kyomei: account %d's plan has ended: %s account %d", d.Requested, verb, d.Account)
	}

	return fmt.Sprintf("kyomei: account %d is at %.0f %% of its %s window, this folder's limit: %s account %d",
		d.Requested, d.Redirect.Percent, d.Redirect.Window, verb, d.Account)
}

package main

// plan_ends_cmd.go: `kyomei plan-ends` keeps the operator's date for when an
// account's plan stops working -- a cancelled subscription runs to the end of
// the paid month, and nothing kyomei reads says when that is.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lucascouts/kyomei/internal/strategy"
)

// noPlanEnd is what stands for a date to clear the one recorded.
const noPlanEnd = "none"

// errPlanEndPast refuses a date that would change nothing: a plan whose end
// has passed may have been renewed, so kyomei does not act on it.
var errPlanEndPast = errors.New("refusing a date in the past")

type planEndView struct {
	Ref    string    `json:"ref"`
	Email  string    `json:"email,omitempty"`
	EndsAt time.Time `json:"endsAt"`
	Passed bool      `json:"passed"`
}

// planEnds is `kyomei plan-ends REF DATE | REF none`, and `kyomei plan-ends`.
func (a *app) planEnds(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	fs := newFlags("plan-ends")
	if ref == "" {
		asJSON := fs.Bool("json", false, "print the versioned JSON contract")
		if err := parse(fs, rest, 0); err != nil {
			return err
		}

		return a.listPlanEnds(*asJSON)
	}
	if err := parse(fs, rest, 1); err != nil {
		return usageError{"plan-ends needs REF and a date (YYYY-MM-DD, or RFC 3339), or REF " + noPlanEnd}
	}
	at, err := readPlanEnd(fs.Arg(0), a.now())
	if err != nil {
		return err
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	placed, err := a.resolvePlaced(state, ref)
	if err != nil {
		return err
	}

	changed := false
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		was, _ := f.PlanEnd(placed.Ref, placed.UUID, placed.Email)
		changed = !was.Equal(at)
		f.SetPlanEnd(placed.asRef(), at)

		return nil
	}); err != nil {
		return err
	}
	if !changed {
		return errNothingToDo
	}
	said := noPlanEnd
	if !at.IsZero() {
		said = at.Local().Format(holdTimeLayout)
	}
	fmt.Fprintf(a.stdout, "%s\t%s\n", placed.Ref, said)

	return nil
}

// readPlanEnd reads a date, or "none" as the zero time. A day with no hour is
// its first moment here: the plan is not counted on for any of that day.
func readPlanEnd(raw string, now time.Time) (time.Time, error) {
	if raw == noPlanEnd {
		return time.Time{}, nil
	}
	at, err := time.ParseInLocation(time.DateOnly, raw, time.Local)
	if err != nil {
		if at, err = time.Parse(time.RFC3339, raw); err != nil {
			return time.Time{}, usageError{fmt.Sprintf("plan-ends: %q is not a date (YYYY-MM-DD, or RFC 3339) nor %q", raw, noPlanEnd)}
		}
	}
	if !at.After(now) {
		return time.Time{}, fmt.Errorf("%w: %s is not after now, %s", errPlanEndPast, at.Local().Format(holdTimeLayout), now.Local().Format(holdTimeLayout))
	}

	return at.UTC().Truncate(time.Second), nil
}

// listPlanEnds shows the dates of the accounts this machine still has.
func (a *app) listPlanEnds(asJSON bool) error {
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	placement, err := a.placement().Read()
	if err != nil {
		return err
	}
	views := []planEndView{}
	for _, p := range a.accounts(state) {
		if at, ok := placement.PlanEnd(p.Ref, p.UUID, p.Email); ok {
			views = append(views, planEndView{p.Ref, p.Email, at, !at.After(a.now())})
		}
	}
	if asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int           `json:"schemaVersion"`
			PlanEnds      []planEndView `json:"planEnds"`
		}{schemaVersion, views})
	}
	if len(views) == 0 {
		return errNothingToDo
	}
	for _, v := range views {
		line := fmt.Sprintf("%s\t%s\t%s", v.Ref, orDash(v.Email), v.EndsAt.Local().Format(holdTimeLayout))
		if v.Passed {
			line += "\t(" + planDatePassed(v.Ref) + ")"
		}
		fmt.Fprintln(a.stdout, line)
	}

	return nil
}

// planDatePassed says what a date that has passed means, and how to drop it.
func planDatePassed(ref string) string {
	return fmt.Sprintf("has passed, and changes nothing: kyomei plan-ends %s %s clears it", ref, noPlanEnd)
}

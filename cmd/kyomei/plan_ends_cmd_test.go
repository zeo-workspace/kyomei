package main

// `kyomei plan-ends`: the operator's date for when an account's plan stops
// working, kept with the account's identity so another login never has it.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

type planEndsJSON struct {
	SchemaVersion int `json:"schemaVersion"`
	PlanEnds      []struct {
		Ref    string    `json:"ref"`
		Email  string    `json:"email"`
		EndsAt time.Time `json:"endsAt"`
		Passed bool      `json:"passed"`
	} `json:"planEnds"`
}

func planEnds(t *testing.T, at time.Time) planEndsJSON {
	t.Helper()
	code, stdout, stderr := runAt(at, "plan-ends", "--json")
	if code != exitActed {
		t.Fatalf("plan-ends --json: exit %d: %s", code, stderr)
	}
	var got planEndsJSON
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}

	return got
}

func TestPlanEndsRecordsListsAndClearsADate(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	now := time.Now()
	day := now.AddDate(0, 0, 9)
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)

	if code, _, _ := runCLIWith(context.Background(), "plan-ends"); code != exitNothing {
		t.Errorf("an empty list: exit %d, want 2", code)
	}
	if got := planEnds(t, now); got.SchemaVersion != schemaVersion || got.PlanEnds == nil || len(got.PlanEnds) != 0 {
		t.Errorf("an empty --json list = %+v, want an empty array", got)
	}

	code, stdout, stderr := runCLIWith(context.Background(), "plan-ends", "home", day.Format("2006-01-02"))
	if code != exitActed || !strings.HasPrefix(stdout, "2\t"+midnight.Format(holdTimeLayout)) {
		t.Fatalf("a bare date: exit %d, %q, %s", code, stdout, stderr)
	}
	got := planEnds(t, now)
	if len(got.PlanEnds) != 1 || got.PlanEnds[0].Ref != "2" || got.PlanEnds[0].Email != "b@example.invalid" ||
		!got.PlanEnds[0].EndsAt.Equal(midnight) || got.PlanEnds[0].Passed {
		t.Fatalf("planEnds = %+v, want account 2 at %s", got.PlanEnds, midnight)
	}
	if code, _, _ := runCLIWith(context.Background(), "plan-ends", "2", day.Format("2006-01-02")); code != exitNothing {
		t.Errorf("the same date again: exit %d, want 2", code)
	}

	exact := now.Add(5 * time.Hour).UTC().Truncate(time.Second)
	mustRun(t, "plan-ends", "2", exact.Format(time.RFC3339))
	if got := planEnds(t, now); len(got.PlanEnds) != 1 || !got.PlanEnds[0].EndsAt.Equal(exact) {
		t.Errorf("an RFC 3339 time: %+v, want %s", got.PlanEnds, exact)
	}
	if got := planEnds(t, now.Add(6*time.Hour)); len(got.PlanEnds) != 1 || !got.PlanEnds[0].Passed {
		t.Errorf("after the date: %+v, want it listed as passed", got.PlanEnds)
	}

	mustRun(t, "plan-ends", "2", "none")
	if got := planEnds(t, now); len(got.PlanEnds) != 0 {
		t.Errorf("after none: %+v", got.PlanEnds)
	}
	if code, _, _ := runCLIWith(context.Background(), "plan-ends", "2", "none"); code != exitNothing {
		t.Errorf("none with no date: exit %d, want 2", code)
	}
}

func TestPlanEndsRefusesThePastAndWhatItCannotRead(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	now := time.Now()
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"plan-ends", "1", now.AddDate(0, 0, -1).Format("2006-01-02")}, exitBlocked},
		{[]string{"plan-ends", "1", now.Format("2006-01-02")}, exitBlocked}, // the day began already
		{[]string{"plan-ends", "1", now.Add(-time.Minute).Format(time.RFC3339)}, exitBlocked},
		{[]string{"plan-ends", "1", "24/12/2099"}, exitError},
		{[]string{"plan-ends", "1", "2099-02-30"}, exitError},
		{[]string{"plan-ends", "1", ""}, exitError},
		{[]string{"plan-ends", "1"}, exitError},
		{[]string{"plan-ends", "1", "2099-01-01", "extra"}, exitError},
		{[]string{"plan-ends", "9", "2099-01-01"}, exitError},
		{[]string{"plan-ends", "t1", "2099-01-01"}, exitError}, // no team here
	} {
		if code, _, stderr := runCLIWith(context.Background(), tc.args...); code != tc.want {
			t.Errorf("%v: exit %d, want %d: %s", tc.args, code, tc.want, stderr)
		}
	}
	if got := planEnds(t, now); len(got.PlanEnds) != 0 {
		t.Errorf("a refused date was recorded: %+v", got.PlanEnds)
	}
}

// A member knows when its team's plan ends as well as its own.
func TestPlanEndsTakesATeamAccount(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTeam(t, nil, teamAccount{Number: 4, Email: "team@example.invalid"})
	mustRun(t, "plan-ends", "t4", "2099-01-01")
	if got := planEnds(t, time.Now()); len(got.PlanEnds) != 1 || got.PlanEnds[0].Ref != "t4" {
		t.Errorf("planEnds = %+v, want t4", got.PlanEnds)
	}
}

// The number of a removed account goes to the next login: what kyomei knew of
// the first one is not true of the second.
func TestARemovedAccountLeavesNothingToTheNextInItsSlot(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	writeQuotaCache(t, map[int]float64{1: 10, 2: 95})
	mustRun(t, "plan-ends", "2", "2099-01-01")
	mustRun(t, "remove", "2")
	if got := planEnds(t, time.Now()); len(got.PlanEnds) != 0 {
		t.Errorf("the removed account's date is still listed: %+v", got.PlanEnds)
	}

	// The same person's account again, so the identity cannot tell them apart.
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-b", Email: "b@example.invalid", OAuth: cliOAuth("c")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, stdout, _ := runCLIWith(context.Background(), "list", "--json")
	var view struct {
		Accounts []struct {
			Number     int             `json:"number"`
			PlanEndsAt *time.Time      `json:"planEndsAt"`
			Usage      json.RawMessage `json:"usage"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Accounts) != 2 || view.Accounts[1].Number != 2 {
		t.Fatalf("accounts = %+v, want the new login in slot 2", view.Accounts)
	}
	if view.Accounts[1].PlanEndsAt != nil || view.Accounts[1].Usage != nil {
		t.Errorf("the new login in slot 2 has the removed account's date or reading: %+v", view.Accounts[1])
	}
	if view.Accounts[0].Usage == nil {
		t.Error("removing account 2 forgot account 1's reading")
	}
}

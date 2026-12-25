package main

// What `list` and `quota` say of a plan that ends or has ended, and the
// messages of the commands that act on it.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// writePlanState puts a plan's state beside the readings writeQuotaCache
// wrote, as a poll would leave it.
func writePlanState(t *testing.T, number int, status string, at time.Time) {
	t.Helper()
	store := &quota.Store{Path: os.Getenv("KYOMEI_QUOTA")}
	if err := store.Update(context.Background(), func(c *quota.Cache) error {
		c.RecordPlan(number, status, at)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

type standingJSON struct {
	Accounts []struct {
		Number        int        `json:"number"`
		PlanEndsAt    *time.Time `json:"planEndsAt"`
		PlanEnded     *bool      `json:"planEnded"`
		PlanStatus    string     `json:"planStatus"`
		PlanCheckedAt *time.Time `json:"planCheckedAt"`
	} `json:"accounts"`
	TeamAccounts []struct {
		Slot       string     `json:"slot"`
		PlanEndsAt *time.Time `json:"planEndsAt"`
	} `json:"teamAccounts"`
}

func TestListAndQuotaJSONCarryThePlansEnd(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedTeam(t, nil, teamAccount{Number: 4, Email: "team@example.invalid"})
	writeQuotaCache(t, map[int]float64{1: 10, 2: 20})
	checked := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	writePlanState(t, 1, "canceled", checked)
	mustRun(t, "plan-ends", "2", "2099-01-01")
	mustRun(t, "plan-ends", "t4", "2099-02-01")

	for _, command := range []string{"list", "quota"} {
		_, stdout, _ := runCLIWith(context.Background(), command, "--json")
		var got standingJSON
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("%s --json: %v", command, err)
		}
		if len(got.Accounts) != 2 {
			t.Fatalf("%s: accounts = %+v", command, got.Accounts)
		}
		one, two := got.Accounts[0], got.Accounts[1]
		if one.PlanEnded == nil || !*one.PlanEnded || one.PlanStatus != "canceled" || one.PlanCheckedAt == nil || !one.PlanCheckedAt.Equal(checked) || one.PlanEndsAt != nil {
			t.Errorf("%s: the ended account = %+v", command, one)
		}
		if two.PlanEnded == nil || *two.PlanEnded || two.PlanStatus != "" || two.PlanCheckedAt != nil || two.PlanEndsAt == nil || two.PlanEndsAt.Local().Year() != 2099 {
			t.Errorf("%s: the account with a date = %+v", command, two)
		}
		if command == "list" && (len(got.TeamAccounts) != 1 || got.TeamAccounts[0].PlanEndsAt == nil) {
			t.Errorf("list: teamAccounts = %+v, want this member's date on t4", got.TeamAccounts)
		}
	}
}

func TestListAndQuotaTextSayWhenAPlanEnds(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedTeam(t, nil, teamAccount{Number: 4, Email: "team@example.invalid"})
	writeQuotaCache(t, map[int]float64{1: 10, 2: 20})
	now := time.Now()
	writePlanState(t, 1, "unpaid", now.Add(-2*time.Hour))
	end := now.Add(50 * time.Hour)
	mustRun(t, "plan-ends", "2", end.Format(time.RFC3339))
	mustRun(t, "plan-ends", "t4", end.Format(time.RFC3339))
	date := end.Local().Format(holdTimeLayout)

	contains := func(at time.Time, command string, want ...string) {
		t.Helper()
		var stdout string
		if command == "quota" {
			_, stdout, _ = quotaAt(at)
		} else {
			_, stdout, _ = runAt(at, command)
		}
		for _, w := range want {
			if !strings.Contains(stdout, w) {
				t.Errorf("%s lacks %q:\n%s", command, w, stdout)
			}
		}
	}
	contains(now, "list", "(plan ended)", "(plan ends "+date+")")
	contains(now, "quota", "plan ended", "unpaid", "asked 2h 0m ago", "plan ends "+date, "in 2d 2h")
	if _, stdout, _ := runAt(now, "list"); strings.Count(stdout, "(plan ends "+date+")") != 2 {
		t.Errorf("list does not show the date of both account 2 and t4:\n%s", stdout)
	}

	after := end.Add(time.Hour)
	contains(after, "list", "has passed", "kyomei plan-ends 2 none", "kyomei plan-ends t4 none")
	contains(after, "quota", "has passed", "kyomei plan-ends 2 none")
	contains(after, "plan-ends", "has passed", "kyomei plan-ends 2 none")
}

// A tick on an account whose plan ended has no window to name: every message
// that names one says the plan instead.
func TestTheMessagesNameTheEndedPlanInsteadOfAWindow(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "policy", "--config-dir", dir, "--weekly", "90")

	// Nowhere to go: account 2 is full.
	writeQuotaCache(t, map[int]float64{1: 10, 2: 100})
	writePlanState(t, 1, "canceled", time.Now())
	runCLIWith(context.Background(), "tick")
	if _, stdout, _ := runCLIWith(context.Background(), "policy", "--list"); !strings.Contains(stdout, "EXHAUSTED (plan ended)") {
		t.Errorf("policy --list does not say why it is stuck:\n%s", stdout)
	}

	// Asked for by an agent start, the ended account gives way to one with room.
	writeQuotaCache(t, map[int]float64{1: 10, 2: 10})
	writePlanState(t, 1, "canceled", time.Now())
	stderr := mustRun(t, "deliver", "1", "--config-dir", dir)
	if !strings.Contains(stderr, "account 1's plan has ended") || !strings.Contains(stderr, "account 2") || strings.Contains(stderr, "0 %") {
		t.Errorf("deliver says: %s", stderr)
	}
	if !holds(dir, cliToken("sk-ant-oat01-", "b")) {
		t.Error("the folder did not get account 2's badge")
	}
}

// The plan's reason reaches a surface through `tick --json`.
func TestTickMovesAFolderOffAnEndedPlan(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "policy", "--config-dir", dir, "--weekly", "90")
	writeQuotaCache(t, map[int]float64{1: 10, 2: 10})
	writePlanState(t, 1, "canceled", time.Now())

	code, stdout, stderr := runCLIWith(context.Background(), "tick", "--json")
	if code != exitActed {
		t.Fatalf("tick exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, `"reason": "`+strategy.ReasonPlanEnded+`"`) || !holds(dir, cliToken("sk-ant-oat01-", "b")) {
		t.Errorf("tick --json = %s", stdout)
	}
}

// FakeProfileEndpoint answers every question about a plan with one word.
type FakeProfileEndpoint struct {
	status string
	asked  int
}

func (f *FakeProfileEndpoint) ReadPlan(context.Context, string) (string, error) {
	f.asked++

	return f.status, nil
}

// The question goes with the usage read, through the command that makes it.
func TestARefreshAsksAboutThePlansOnce(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	plans := &FakeProfileEndpoint{status: "active"}
	refresh := func() string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := runWith(context.Background(), []string{"quota", "--refresh", "--all", "--json"}, &stdout, &stderr, deps{
			secrets: testSecrets, quota: &FakeUsageEndpoint{}, plans: plans, sessions: func() []platform.ClaudeSession { return nil },
		}); code != exitActed {
			t.Fatalf("quota --refresh: exit %d: %s", code, stderr.String())
		}

		return stdout.String()
	}
	if out := refresh(); plans.asked != 2 || strings.Count(out, `"planStatus": "active"`) != 2 {
		t.Errorf("asked %d times for two accounts:\n%s", plans.asked, out)
	}
	if refresh(); plans.asked != 2 {
		t.Errorf("asked again within the day: %d", plans.asked)
	}
}

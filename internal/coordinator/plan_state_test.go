package coordinator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// FakePlanEndpoint stands in for /api/oauth/profile and keeps the bearers it
// was handed.
type FakePlanEndpoint struct {
	status string
	err    error
	tokens []string
}

func (f *FakePlanEndpoint) ReadPlan(_ context.Context, accessToken string) (string, error) {
	f.tokens = append(f.tokens, accessToken)

	return f.status, f.err
}

type planRig struct {
	*fixture
	usage  *FakeUsageEndpoint
	plan   *FakePlanEndpoint
	events *bytes.Buffer
	now    time.Time
}

// newPlanRig holds one account whose token lives for expiresIn.
func newPlanRig(t *testing.T, expiresIn time.Duration) *planRig {
	t.Helper()
	f, usage := quotaFixture(t, expiresIn)
	r := &planRig{fixture: f, usage: usage, plan: &FakePlanEndpoint{status: "active"}, events: &bytes.Buffer{}, now: testNow}
	f.keyring.Plans = r.plan
	f.keyring.Events = observability.NewEmitter(r.events, slog.LevelDebug)
	f.keyring.Renewal.Now = func() time.Time { return r.now }

	return r
}

// pollAt polls once, some time after testNow.
func (r *planRig) pollAt(t *testing.T, after time.Duration) QuotaPolled {
	t.Helper()
	r.now = testNow.Add(after)

	return r.poll(t)
}

func (r *planRig) state(t *testing.T) quota.PlanState {
	t.Helper()
	cache, err := r.keyring.QuotaStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	usage, _ := cache.Of(1)

	return usage.Plan
}

func TestAPollAsksForThePlanOnceADayAndHourlyOnceItEnded(t *testing.T) {
	r := newPlanRig(t, 90*time.Hour)
	for _, step := range []struct {
		after  time.Duration
		status string
		asked  int
	}{
		{0, "active", 1},
		{time.Hour, "canceled", 1},
		{24 * time.Hour, "canceled", 2},
		{24*time.Hour + 30*time.Minute, "canceled", 2},
		{25 * time.Hour, "canceled", 3},
		{26 * time.Hour, "active", 4},
		{27 * time.Hour, "active", 4},
	} {
		r.plan.status = step.status
		if p := r.pollAt(t, step.after); !p.Read || p.Error != "" {
			t.Fatalf("poll at +%v = %+v", step.after, p)
		}
		if len(r.plan.tokens) != step.asked {
			t.Errorf("at +%v the plan was asked for %d times, want %d", step.after, len(r.plan.tokens), step.asked)
		}
	}
	if r.plan.tokens[0] != token("sk-ant-oat01-", "a") {
		t.Error("the plan was asked for with another token")
	}
	// Once for each change, not for each answer.
	for _, event := range []string{`"event":"plan-ended"`, `"event":"plan-resumed"`} {
		if n := strings.Count(r.events.String(), event); n != 1 {
			t.Errorf("%s was logged %d times:\n%s", event, n, r.events)
		}
	}
}

// A cancelled plan can refuse its usage and still answer here.
func TestAFailedUsageReadStillAsksForThePlan(t *testing.T) {
	r := newPlanRig(t, 90*time.Hour)
	r.usage.err, r.plan.status = &quota.StatusError{Status: 403}, "canceled"
	if p := r.pollAt(t, 0); p.Error != "http-403" || !r.state(t).Ended() {
		t.Errorf("poll = %+v, plan %+v", p, r.state(t))
	}
}

func TestARefusedAccountIsAskedForWithItsNewToken(t *testing.T) {
	r := newPlanRig(t, 8*time.Hour)
	r.usage.err, r.plan.status = &quota.StatusError{Status: 401}, "expired"
	r.pollAt(t, 0)
	if len(r.plan.tokens) != 1 || r.plan.tokens[0] != token("sk-ant-oat01-", "l") {
		t.Errorf("asked %d times, not once with the token the refusal renewed", len(r.plan.tokens))
	}
}

func TestAThrottledAccountIsNotAskedForItsPlan(t *testing.T) {
	r := newPlanRig(t, 90*time.Hour)
	r.usage.err = &quota.RateLimitedError{}
	r.pollAt(t, 0)
	r.pollAt(t, time.Minute) // still backing off: not even its usage is read
	if len(r.plan.tokens) != 0 {
		t.Errorf("the plan was asked for %d times after a 429", len(r.plan.tokens))
	}
	r.usage.err = nil
	if r.pollAt(t, 2*time.Hour); len(r.plan.tokens) != 1 {
		t.Error("the 429 used up the plan's turn")
	}
}

func TestAFailedPlanReadChangesNothingAndIsNoUsageFailure(t *testing.T) {
	r := newPlanRig(t, 90*time.Hour)
	r.plan.status = "canceled"
	r.pollAt(t, 0)
	r.plan.status, r.plan.err = "", errors.New("secret@example.invalid")
	p := r.pollAt(t, 2*time.Hour)
	if !p.Read || p.Error != "" || p.Skipped != "" {
		t.Errorf("poll = %+v: the plan's failure became the usage's", p)
	}
	cache, _ := r.keyring.QuotaStore.Read()
	usage, _ := cache.Of(1)
	if !usage.Plan.Ended() || !usage.Plan.ReadAt.Equal(testNow) || usage.LastError != "" {
		t.Errorf("cache = %+v, want the first answer and no error", usage)
	}
	if r.pollAt(t, 2*time.Hour+time.Minute); len(r.plan.tokens) != 2 {
		t.Errorf("asked %d times: a failure is not tried again at every poll", len(r.plan.tokens))
	}
	if strings.Contains(r.events.String(), "secret") {
		t.Errorf("the log carries the error's text:\n%s", r.events)
	}
}

func TestNoPlanIsReadWithoutAUsageRead(t *testing.T) {
	r := newPlanRig(t, 90*time.Hour)
	for name, change := range map[string]func(*vault.Account){
		"quarantined": func(a *vault.Account) { a.Quarantined = true },
		"exported":    func(a *vault.Account) { a.Quarantined, a.ExportedAt = false, &r.now },
		"long-lived":  func(a *vault.Account) { a.ExportedAt, a.LongLived = nil, true },
	} {
		if err := r.keyring.Store.Update(context.Background(), func(st *vault.State) error {
			st.Accounts[0].Quarantined, st.Accounts[0].ExportedAt, st.Accounts[0].LongLived = false, nil, false
			change(&st.Accounts[0])

			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if p := r.pollAt(t, 0); p.Skipped != name || len(r.plan.tokens) != 0 {
			t.Errorf("poll = %+v, and the plan was asked for %d times", p, len(r.plan.tokens))
		}
	}
}

// The read after `resets use` is the reset's, not a poll: it asks for usage only.
func TestAResetsOwnReadDoesNotAskForThePlan(t *testing.T) {
	rig := newResetRig(t, 8*time.Hour)
	plan := &FakePlanEndpoint{status: "canceled"}
	rig.keyring.Plans = plan
	if _, err := rig.use("1", ""); err != nil {
		t.Fatal(err)
	}
	if rig.usage.calls() == 0 || len(plan.tokens) != 0 {
		t.Errorf("%d usage reads and %d plan reads, want some and none", rig.usage.calls(), len(plan.tokens))
	}
}

func (r *swapRig) plan(t *testing.T, account int, status string) {
	t.Helper()
	if err := r.keyring.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.RecordPlan(account, status, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAutoSwapLeavesAnEndedPlanAtOnce(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	events := &bytes.Buffer{}
	rig.keyring.Events = observability.NewEmitter(events, slog.LevelDebug)
	rig.plan(t, 1, "canceled") // never read, and nowhere near a threshold

	// Nowhere to go yet: said once, with the reason.
	first, err := rig.keyring.AutoSwap(context.Background())
	if err != nil || !first[0].Exhausted || !first[0].Notify || first[0].Reason != strategy.ReasonPlanEnded {
		t.Fatalf("results = %+v, %v", first, err)
	}
	if second, _ := rig.keyring.AutoSwap(context.Background()); second[0].Notify {
		t.Error("said twice")
	}

	rig.usage(t, 2, 80)
	results, err := rig.keyring.AutoSwap(context.Background())
	if err != nil || !results[0].Swapped || results[0].Reason != strategy.ReasonPlanEnded || rig.deliveredTo(t) != 2 {
		t.Fatalf("results = %+v, %v; delivered to %d", results, err, rig.deliveredTo(t))
	}
	if n := strings.Count(events.String(), `"reason":"plan-ended"`); n != 2 {
		t.Errorf("the reason is in %d events, want the warning's and the swap's:\n%s", n, events)
	}
}

func TestAutoSwapNeverMovesAFolderToAnEndedPlan(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 0)
	rig.plan(t, 2, "unpaid")
	results, err := rig.keyring.AutoSwap(context.Background())
	if err != nil || !results[0].Exhausted || rig.deliveredTo(t) != 1 {
		t.Errorf("results = %+v, %v", results, err)
	}
	rig.plan(t, 2, "past_due") // means nothing
	if results, _ = rig.keyring.AutoSwap(context.Background()); !results[0].Swapped {
		t.Errorf("results = %+v: past_due kept the folder", results)
	}
}

func TestADeliveryGoesAroundAnEndedPlan(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 2, 10)
	rig.plan(t, 1, "canceled")
	delivered, err := rig.keyring.DeliverChoice(context.Background(), "1", rig.dir)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 2 || delivered.Requested != 1 || delivered.Redirect == nil || delivered.Redirect.Reason != strategy.ReasonPlanEnded {
		t.Errorf("delivered = %+v, redirect %+v", delivered, delivered.Redirect)
	}
}

// Candidates carry the operator's date and why an account is out, each
// checked against the account the choice was made for.
func TestCandidatesCarryThePlansEnd(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 10)
	rig.plan(t, 2, "expired")
	rig.keyring.Placement = &strategy.PlacementStore{Path: filepath.Join(rig.root, "placement.json")}
	ends := testNow.Add(72 * time.Hour)
	if err := rig.keyring.Placement.Update(context.Background(), func(f *strategy.PlacementFile) error {
		f.SetPlanEnd(strategy.AccountRef{Ref: "1", AccountUUID: "acct-one"}, ends)
		f.SetPlanEnd(strategy.AccountRef{Ref: "2", AccountUUID: "someone-else"}, ends)
		f.SetDisabled(strategy.AccountRef{Ref: "1", AccountUUID: "acct-one"}, true)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := rig.keyring.Candidates()
	if err != nil {
		t.Fatal(err)
	}
	said := func(c strategy.Candidate) string {
		return fmt.Sprintf("%v %q ended %v, date %v", c.Eligible, c.Out, c.Ended, !c.EndsAt.IsZero())
	}
	if said(got[0]) != `false "disabled" ended false, date true` || !got[0].EndsAt.Equal(ends) || said(got[1]) != `true "" ended true, date false` {
		t.Errorf("candidates: %s; %s", said(got[0]), said(got[1]))
	}
}

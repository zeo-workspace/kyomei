package strategy

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// pooled is an account read just now: its 5 h window resets in fiveReset and
// its week in weekReset, 0 leaving the reset out as the endpoint does for a
// window that has not started. perHour and perHourWeek are its measured speed.
func pooled(n int, five float64, fiveReset time.Duration, week float64, weekReset time.Duration, perHour, perHourWeek float64) Candidate {
	r := &quota.Reading{ReadAt: now, ExtraState: quota.ExtraOff}
	for _, w := range []quota.Window{
		{Name: quota.FiveHour, Percent: five, ResetsAt: now.Add(fiveReset), PerHour: perHour},
		{Name: weekly, Percent: week, ResetsAt: now.Add(weekReset), PerHour: perHourWeek},
	} {
		if w.ResetsAt.Equal(now) {
			w.ResetsAt = time.Time{}
		}
		r.Windows = append(r.Windows, w)
	}

	return onPlan(n, r, "max/20x")
}

func forecastOne(t *testing.T, accounts ...Candidate) PoolForecast {
	t.Helper()
	got := ForecastPools(accounts, false, now)
	if len(got) != 1 {
		t.Fatalf("forecasts = %+v, want one", got)
	}

	return got[0]
}

// in is a time as hours from now, "-" when there is none.
func in(at time.Time) string {
	if at.IsZero() {
		return "-"
	}

	return at.Sub(now).Round(time.Minute).String()
}

func TestAPoolRunsOutWhenNoAccountHasRoom(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		name     string
		accounts []Candidate
		out      string
		room     string
	}{
		{"one-account-fills-before-its-reset", []Candidate{pooled(1, 40, 3*time.Hour, 10, 3*day, 30, 1)}, "2h0m0s", "3h0m0s"},
		{"its-week-fills-first", []Candidate{pooled(1, 0, 0, 90, 3*day, 10, 5)}, "2h0m0s", "72h0m0s"},
		{
			// 2 has more to lose and is taken first: its window starts now, is
			// full in 100 min and empty again at 5 h. 1's has reset by then, so
			// it lasts 100 min more.
			"an-idle-window-starts-when-it-is-first-used",
			[]Candidate{pooled(1, 40, 90*time.Minute, 10, 3*day, 60, 1), pooled(2, 0, 0, 10, 3*day, 0, 0)},
			"3h20m0s", "5h0m0s",
		},
		{
			"both-weeks-are-gone",
			[]Candidate{pooled(1, 0, 0, 10, 3*day, 10, 5), pooled(2, 0, 0, 10, 3*day, 0, 0)}, "36h0m0s", "72h0m0s",
		},
		{
			// They turn about every 3 h 20. 1's week is gone at 34 h 40, in its
			// sixth turn, and 2 waits for the window it filled to reset at 35 h.
			"one-week-is-gone-while-the-other-waits",
			[]Candidate{pooled(1, 0, 0, 10, 3*day, 30, 5), pooled(2, 0, 0, 10, 3*day, 0, 0)}, "34h40m0s", "35h0m0s",
		},
		{
			// 2 lasts 10 h. 1's week has started over by then, and its 100
			// points last 20 h more.
			"a-week-that-resets-is-empty-again",
			[]Candidate{pooled(1, 0, 0, 100, 8*time.Hour, 1, 5), pooled(2, 0, 0, 50, 6*day, 0, 0)}, "30h0m0s", "144h0m0s",
		},
		{"its-plan-ends-first", []Candidate{endsIn(pooled(1, 40, 3*time.Hour, 10, 3*day, 30, 1), time.Hour)}, "1h0m0s", "-"},
		{"its-plan-ended-before-the-window-would-reset", []Candidate{endsIn(pooled(1, 40, 3*time.Hour, 10, 3*day, 30, 1), 150*time.Minute)}, "2h0m0s", "-"},
		{"a-date-that-passed-changes-nothing", []Candidate{endsIn(pooled(1, 40, 3*time.Hour, 10, 3*day, 30, 1), -time.Hour)}, "2h0m0s", "3h0m0s"},
		{"a-full-window-with-no-known-reset", []Candidate{pooled(1, 40, 0, 10, 3*day, 30, 1)}, "2h0m0s", "-"},
		// Full is measured, whatever the speed.
		{"all-full-now", []Candidate{pooled(1, 100, time.Hour, 10, 3*day, 0, 0), pooled(2, 0, 0, 100, 2*day, 0, 0)}, "0s", "1h0m0s"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := forecastOne(t, c.accounts...)
			if got.State != PoolOut || in(got.OutAt) != c.out || in(got.RoomAt) != c.room {
				t.Errorf("forecast = %s, out %s, room %s; want out %s, room %s", got.State, in(got.OutAt), in(got.RoomAt), c.out, c.room)
			}
		})
	}
}

// The reading is from a moment ago: what was used since counts too.
func TestAPoolStartsFromTheUseReckonedNow(t *testing.T) {
	c := pooled(1, 40, 3*time.Hour, 10, 72*time.Hour, 30, 1)
	c.Reading.ReadAt = now.Add(-10 * time.Minute)
	if got := forecastOne(t, c); in(got.OutAt) != "1h50m0s" {
		t.Errorf("out in %s, want 1h50m0s", in(got.OutAt))
	}
}

// No speed, or half of it, is not a promise that the quota lasts.
func TestAPoolWithoutAMeasuredDemandIsUnknown(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		name          string
		account       Candidate
		state, reason string
		demand        string
	}{
		{"nothing-measured", pooled(1, 40, 3*time.Hour, 10, 3*day, 0, 0), PoolUnknown, PoolNoDemand, "[]"},
		{"nothing-measured-though-its-plan-ends", endsIn(pooled(1, 40, 3*time.Hour, 10, 3*day, 0, 0), 2*day), PoolUnknown, PoolNoDemand, "[]"},
		{"measured-and-it-lasts", pooled(1, 0, 0, 10, 3*day, 1, 0.1), PoolLasts, "", "[{five_hour 1} {seven_day 0.1}]"},
		{"weekly-not-measured-and-it-would-last", pooled(1, 0, 0, 10, 3*day, 1, 0), PoolUnknown, PoolNoDemand, "[{five_hour 1}]"},
		{"five-hour-not-measured-and-it-would-last", pooled(1, 0, 0, 10, 3*day, 0, 0.1), PoolUnknown, PoolNoDemand, "[{seven_day 0.1}]"},
		// The missing one could only bring it closer.
		{"weekly-not-measured-and-it-runs-out", pooled(1, 40, 3*time.Hour, 10, 3*day, 30, 0), PoolOut, "", "[{five_hour 30}]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := forecastOne(t, c.account)
			if got.State != c.state || got.Reason != c.reason || fmt.Sprint(got.Demand) != c.demand {
				t.Errorf("forecast = %+v, want %s %q with demand %s", got, c.state, c.reason, c.demand)
			}
			if got.State != PoolOut && !got.OutAt.IsZero() {
				t.Errorf("a time out of a forecast that has none: %v", got.OutAt)
			}
		})
	}
}

func TestAForecastLooksOneWeekAhead(t *testing.T) {
	for hours, want := range map[float64]string{162: PoolOut, 174: PoolLasts} {
		// 90 points of its week are left, and no reset brings them back.
		if got := forecastOne(t, pooled(1, 0, 0, 10, 0, 1, 90/hours)); got.State != want {
			t.Errorf("a week that is full in %v h: %+v, want %s", hours, got, want)
		}
	}
}

func TestAPoolNamesEveryAccountItLeavesOut(t *testing.T) {
	out := func(n int, why string) Candidate {
		c := pooled(n, 0, 0, 0, 0, 5, 5)
		c.Eligible, c.Out = false, why

		return c
	}
	stale := pooled(6, 0, 0, 0, 0, 5, 5)
	stale.Reading.ReadAt = now.Add(-FreshFor - time.Second)
	billable := pooled(8, 0, 0, 0, 0, 5, 5)
	billable.Reading.ExtraState = quota.ExtraOn
	accounts := []Candidate{
		pooled(1, 40, 3*time.Hour, 10, 72*time.Hour, 30, 1),
		out(2, OutDisabled), out(3, OutPaused), out(4, OutQuarantined), out(5, OutExported), stale,
		ended(onPlan(7, nil, "max/20x")), billable, onPlan(9, nil, "max/20x"),
	}
	got := forecastOne(t, accounts...)
	want := []PoolExclusion{
		{2, OutDisabled}, {3, OutPaused}, {4, OutQuarantined}, {5, OutExported}, {6, PoolNoReading},
		{7, ReasonPlanEnded}, {8, HeldExtraUsage}, {9, PoolNoReading},
	}
	if !slices.Equal(got.Excluded, want) || !slices.Equal(got.Accounts, []int{1}) {
		t.Errorf("accounts %v, excluded %v\nwant 1, %v", got.Accounts, got.Excluded, want)
	}
	// None of them lends its room, nor adds its speed.
	if in(got.OutAt) != "2h0m0s" || fmt.Sprint(got.Demand) != "[{five_hour 30} {seven_day 1}]" {
		t.Errorf("out in %s at %v: an account left out was counted", in(got.OutAt), got.Demand)
	}
	allowed := ForecastPools(accounts, true, now)[0]
	if !slices.Contains(allowed.Accounts, 8) {
		t.Errorf("accounts = %v: a policy that allows extra usage can use 8", allowed.Accounts)
	}

	if got := forecastOne(t, onPlan(1, nil, "max/20x"), out(2, OutDisabled)); got.State != PoolUnknown || got.Reason != PoolNoReading {
		t.Errorf("no fresh reading: %+v", got)
	}
	if got := forecastOne(t, out(2, OutDisabled)); got.State != PoolUnknown || got.Reason != PoolNoAccount {
		t.Errorf("no account at all: %+v", got)
	}
}

func TestEachPlanHasAForecastOfItsOwn(t *testing.T) {
	on := func(plan string, c Candidate) Candidate {
		c.Plan = plan

		return c
	}
	busy, idle := pooled(1, 40, 3*time.Hour, 10, 72*time.Hour, 30, 1), pooled(2, 0, 0, 0, 0, 0, 0)
	got := ForecastPools([]Candidate{busy, on("pro/", idle)}, false, now)
	if len(got) != 2 || got[0].Plan != "max/20x" || got[1].Plan != "pro/" {
		t.Fatalf("forecasts = %+v, want one per plan in the accounts' order", got)
	}
	if got[0].State != PoolOut || got[1].State != PoolUnknown {
		t.Errorf("one plan's room or speed was lent to the other: %+v", got)
	}

	// Accounts whose plan nobody knows may be of different sizes.
	if got := forecastOne(t, on("", busy), on("", idle)); got.State != PoolUnknown || got.Reason != PoolPlanUnknown {
		t.Errorf("two accounts of unknown plans: %+v", got)
	}
	if got := forecastOne(t, on("", busy)); got.State != PoolOut {
		t.Errorf("one account is a pool whatever its plan: %+v", got)
	}
}

// The forecast is worked out on copies.
func TestForecastPoolsLeavesTheReadingsAlone(t *testing.T) {
	c := pooled(1, 40, 3*time.Hour, 10, 72*time.Hour, 30, 1)
	before := fmt.Sprintf("%+v", *c.Reading)
	ForecastPools([]Candidate{c}, false, now)
	if after := fmt.Sprintf("%+v", *c.Reading); after != before {
		t.Errorf("the reading changed\nfrom %s\nto   %s", before, after)
	}
}

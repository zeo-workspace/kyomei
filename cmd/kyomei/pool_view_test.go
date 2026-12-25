package main

// The forecast at the end of `kyomei quota`: when the accounts of one plan are
// all full. The arithmetic is strategy.ForecastPools'; this is what is shown.

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

type poolJSON struct {
	Pool []struct {
		Plan *struct {
			Subscription string `json:"subscription"`
			Tier         string `json:"tier"`
		} `json:"plan"`
		Accounts []int `json:"accounts"`
		Excluded []struct {
			Number int    `json:"number"`
			Reason string `json:"reason"`
		} `json:"excluded"`
		Demand []struct {
			Name    string  `json:"name"`
			PerHour float64 `json:"perHour"`
		} `json:"demand"`
		State       string     `json:"state"`
		Reason      string     `json:"reason"`
		OutAt       *time.Time `json:"outAt"`
		RoomAgainAt *time.Time `json:"roomAgainAt"`
	} `json:"pool"`
}

// quotaAt is `kyomei quota` at now, on a machine where no Claude Code runs.
func quotaAt(now time.Time, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), append([]string{"quota"}, args...), &stdout, &stderr, deps{
		secrets: testSecrets, now: func() time.Time { return now }, sessions: func() []platform.ClaudeSession { return nil },
	})

	return code, stdout.String(), stderr.String()
}

func poolAt(t *testing.T, now time.Time) poolJSON {
	t.Helper()
	code, stdout, stderr := quotaAt(now, "--json")
	if code != exitActed {
		t.Fatalf("quota --json: exit %d: %s", code, stderr)
	}
	var got poolJSON
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}

	return got
}

// planned is an OAuth block on a plan, with a token that lasts.
func planned(t *testing.T, fill, subscription, tier string) json.RawMessage {
	t.Helper()
	block := map[string]any{}
	if err := json.Unmarshal(cliOAuth(fill), &block); err != nil {
		t.Fatal(err)
	}
	block["subscriptionType"], block["rateLimitTier"] = subscription, tier
	raw, err := json.Marshal(block)
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

// poolVault holds accounts 1 and 2 on Max 20x and account 3 on Pro.
func poolVault(t *testing.T) *cliHost {
	t.Helper()
	h := newCLIHost(t, false)
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-a", Email: "a@example.invalid", OAuth: planned(t, "a", "max", "default_claude_max_20x")})
		st.Upsert(vault.Account{AccountUUID: "acct-b", Alias: "home", Email: "b@example.invalid", OAuth: planned(t, "b", "max", "default_claude_max_20x")})
		st.Upsert(vault.Account{AccountUUID: "acct-c", Email: "c@example.invalid", OAuth: planned(t, "c", "pro", "default_claude_ai")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return h
}

// writeReadings puts each account's windows in the quota cache, read at now.
func writeReadings(t *testing.T, now time.Time, extra quota.ExtraState, windows map[int][]quota.Window) {
	t.Helper()
	path := t.TempDir() + "/quota.json"
	t.Setenv("KYOMEI_QUOTA", path)
	if err := (&quota.Store{Path: path}).Update(context.Background(), func(c *quota.Cache) error {
		for number, w := range windows {
			c.Record(number, quota.Reading{Windows: w, ReadAt: now, ExtraState: extra}, nil, now)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func weekAt(percent, perHour float64, resetsAt time.Time) []quota.Window {
	return []quota.Window{{Name: "seven_day", Percent: percent, PerHour: perHour, ResetsAt: resetsAt}}
}

func TestQuotaForecastsEachPlansAccountsTogether(t *testing.T) {
	poolVault(t)
	now := time.Now().Truncate(time.Second)
	// Max: 5 points left on each at 5 an hour together: out in 2 h, and room
	// again at account 1's reset. Pro: read, and nothing measured.
	writeReadings(t, now, quota.ExtraOff, map[int][]quota.Window{
		1: weekAt(95, 5, now.Add(10*time.Hour)),
		2: weekAt(95, 0, now.Add(60*time.Hour)),
		3: weekAt(20, 0, now.Add(60*time.Hour)),
	})

	got := poolAt(t, now)
	if len(got.Pool) != 2 {
		t.Fatalf("pool = %+v, want one entry for each plan", got.Pool)
	}
	maxPool, pro := got.Pool[0], got.Pool[1]
	if maxPool.Plan == nil || maxPool.Plan.Subscription != "max" || maxPool.Plan.Tier != "default_claude_max_20x" || len(maxPool.Accounts) != 2 {
		t.Errorf("the Max pool = %+v", maxPool)
	}
	if maxPool.State != "out" || maxPool.OutAt == nil || !maxPool.OutAt.Equal(now.Add(2*time.Hour)) || maxPool.RoomAgainAt == nil || !maxPool.RoomAgainAt.Equal(now.Add(10*time.Hour)) {
		t.Errorf("the Max pool's forecast = %+v (out %v, room %v)", maxPool, maxPool.OutAt, maxPool.RoomAgainAt)
	}
	if len(maxPool.Demand) != 1 || maxPool.Demand[0].Name != "seven_day" || maxPool.Demand[0].PerHour != 5 {
		t.Errorf("the Max pool's demand = %+v", maxPool.Demand)
	}
	if pro.State != "unknown" || pro.Reason != "no-demand" || pro.OutAt != nil || pro.RoomAgainAt != nil {
		t.Errorf("the Pro pool = %+v, want unknown", pro)
	}

	_, stdout, _ := quotaAt(now)
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	last := lines[len(lines)-2:]
	for _, want := range []string{"Max 20x", "2 accounts", "in 2h 0m", "in 10h 0m", "sooner if the 5h window"} {
		if !strings.Contains(last[0], want) {
			t.Errorf("the Max line lacks %q: %s", want, last[0])
		}
	}
	if !strings.Contains(last[1], "default_claude_ai, 1 account: no forecast, the speed") {
		t.Errorf("the Pro line: %s", last[1])
	}
}

func TestQuotaNamesTheAccountsAForecastLeavesOut(t *testing.T) {
	poolVault(t)
	now := time.Now().Truncate(time.Second)
	week := func(perHour float64) []quota.Window { return weekAt(10, perHour, now.Add(60*time.Hour)) }
	writeReadings(t, now, quota.ExtraOff, map[int][]quota.Window{1: week(1), 2: week(1)})
	mustRun(t, "disable", "2")

	got := poolAt(t, now)
	if len(got.Pool) != 2 || len(got.Pool[0].Accounts) != 1 || len(got.Pool[0].Excluded) != 1 ||
		got.Pool[0].Excluded[0].Number != 2 || got.Pool[0].Excluded[0].Reason != "disabled" {
		t.Fatalf("pool = %+v, want account 2 left out as disabled", got.Pool)
	}
	if pro := got.Pool[1]; pro.Accounts == nil || len(pro.Accounts) != 0 || pro.Reason != "no-fresh-reading" {
		t.Errorf("the Pro pool = %+v, want no account and its reason", pro)
	}
	_, stdout, _ := quotaAt(now)
	for _, want := range []string{"1 left out: 2 home (disabled)", "default_claude_ai: no account to count · 1 left out: 3 (no recent reading)"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("quota lacks %q:\n%s", want, stdout)
		}
	}
}

// Accounts that may bill extra usage are in only once a policy lets the
// automatic swap use them.
func TestAForecastCountsExtraUsageAccountsWhenAPolicyDoes(t *testing.T) {
	h := poolVault(t)
	now := time.Now().Truncate(time.Second)
	writeReadings(t, now, quota.ExtraOn, map[int][]quota.Window{1: weekAt(100, 0, now.Add(3*time.Hour)), 2: weekAt(100, 0, now.Add(6*time.Hour))})
	if got := poolAt(t, now); len(got.Pool[0].Accounts) != 0 || len(got.Pool[0].Excluded) != 2 || got.Pool[0].Excluded[0].Reason != "extra-usage" {
		t.Errorf("pool = %+v, want both left out for extra usage", got.Pool[0])
	}

	dir := h.jail(t, "web")
	mustRun(t, "policy", "--config-dir", dir, "--weekly", "90", "--allow-extra-usage")
	got := poolAt(t, now)
	if len(got.Pool[0].Accounts) != 2 || got.Pool[0].State != "out" || got.Pool[0].OutAt == nil || !got.Pool[0].OutAt.Equal(now) {
		t.Errorf("pool = %+v, want both in, and full now", got.Pool[0])
	}
	if _, stdout, _ := quotaAt(now); !strings.Contains(stdout, "all full now") || !strings.Contains(stdout, "in 3h 0m") {
		t.Errorf("quota does not say they are full now:\n%s", stdout)
	}
}

// The forecast is an addition: what stops it does not stop the listing.
func TestQuotaListsTheAccountsWhenTheForecastCannotBeMade(t *testing.T) {
	poolVault(t)
	t.Setenv("KYOMEI_QUOTA", t.TempDir()) // a directory where the cache should be
	code, stdout, stderr := quotaAt(time.Now(), "--json")
	var got struct {
		Accounts []json.RawMessage `json:"accounts"`
		Pool     []json.RawMessage `json:"pool"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); code != exitActed || err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, stderr)
	}
	if len(got.Accounts) != 3 || got.Pool == nil || len(got.Pool) != 0 || !strings.Contains(stderr, "forecast") {
		t.Errorf("%d accounts, pool %v, stderr %q", len(got.Accounts), got.Pool, stderr)
	}
}

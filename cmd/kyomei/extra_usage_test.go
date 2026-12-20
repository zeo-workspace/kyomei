package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
)

// usageCache is an empty usage cache of the test's own.
func usageCache(t *testing.T) *quota.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "quota.json")
	t.Setenv("KYOMEI_QUOTA", path)

	return &quota.Store{Path: path}
}

func allowedExtra(t *testing.T) (allowed bool, fiveHour float64) {
	t.Helper()
	_, stdout, _ := runCLI("policy", "--list", "--json")
	var got struct {
		Dirs []struct {
			Policy struct {
				FiveHour float64 `json:"fiveHour"`
				Allow    bool    `json:"allowExtraUsage"`
			} `json:"policy"`
		} `json:"dirs"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || len(got.Dirs) != 1 {
		t.Fatalf("%v: %s", err, stdout)
	}

	return got.Dirs[0].Policy.Allow, got.Dirs[0].Policy.FiveHour
}

func TestAllowExtraUsageIsAChoiceOfItsOwn(t *testing.T) {
	dir := policyVault(t)
	if code, _, _ := runCLI("policy", "--config-dir", dir, "--allow-extra-usage"); code != exitError {
		t.Errorf("without a policy: exit %d, want %d", code, exitError)
	}
	for _, step := range []struct {
		args     []string
		allowed  bool
		fiveHour float64
	}{
		{[]string{"--five-hour", "90"}, false, 90},
		{[]string{"--allow-extra-usage"}, true, 90},
		{[]string{"--five-hour", "80"}, true, 80}, // a caller that does not know the flag
		{[]string{"--allow-extra-usage=false"}, false, 80},
	} {
		code, _, stderr := runCLI(append([]string{"policy", "--config-dir", dir}, step.args...)...)
		if allowed, fiveHour := allowedExtra(t); code != exitActed || allowed != step.allowed || fiveHour != step.fiveHour {
			t.Errorf("%v: exit %d, allowed %v, five-hour %v; %s", step.args, code, allowed, fiveHour, stderr)
		}
	}
}

// The whole way: the one account with room bills extra usage, so the folder
// stays and the list says why; allowed, the next tick moves it.
func TestTickStopsAtABillableAccountUntilAllowed(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "policy", "--config-dir", dir, "--weekly", "90")
	store := usageCache(t)
	record := func(number int, percent float64, state quota.ExtraState) {
		t.Helper()
		now := time.Now()
		if err := store.Update(context.Background(), func(c *quota.Cache) error {
			c.Record(number, quota.Reading{
				ReadAt: now, ExtraState: state,
				Windows: []quota.Window{{Name: "seven_day", Percent: percent, ResetsAt: now.Add(72 * time.Hour)}},
			}, nil, now)

			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	record(1, 95, quota.ExtraOff)
	record(2, 10, quota.ExtraOn)

	runCLIWith(context.Background(), "tick")
	if !holds(dir, badgeA) {
		t.Fatal("the folder moved to an account that bills extra usage")
	}
	if _, stdout, _ := runCLIWith(context.Background(), "policy", "--list"); !strings.Contains(stdout, "paid extra usage") {
		t.Errorf("the list does not say what held it: %s", stdout)
	}
	if _, stdout, _ := runCLIWith(context.Background(), "quota"); !strings.Contains(stdout, "extra usage ON") {
		t.Errorf("quota does not show it: %s", stdout)
	}

	mustRun(t, "policy", "--config-dir", dir, "--allow-extra-usage")
	mustRun(t, "tick")
	if !holds(dir, badgeB) {
		t.Error("allowed, and the folder still did not move")
	}
}

func TestAPausedAccountIsShownAndSaidOnce(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	store := usageCache(t)
	if err := store.Update(context.Background(), func(c *quota.Cache) error {
		now := time.Now()
		c.Record(1, quota.Reading{}, &quota.StatusError{Status: 401}, now)
		c.Refuse(1, now)
		c.Record(2, quota.Reading{ReadAt: now}, nil, now)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	notifier := &FakeNotifier{}
	for range 2 {
		var stdout, stderr bytes.Buffer
		runWith(context.Background(), []string{"tick"}, &stdout, &stderr, deps{notifier: notifier})
	}
	if len(notifier.notices) != 1 || notifier.notices[0].Account != 1 || notifier.notices[0].Reason != platform.ReasonAccessRefused {
		t.Errorf("notices = %+v, want one for account 1", notifier.notices)
	}
	if _, stdout, _ := runCLIWith(context.Background(), "list"); strings.Count(stdout, "paused") != 1 {
		t.Errorf("list: %s", stdout)
	}
	if _, stdout, _ := runCLIWith(context.Background(), "quota"); !strings.Contains(stdout, "PAUSED") {
		t.Errorf("quota: %s", stdout)
	}
}

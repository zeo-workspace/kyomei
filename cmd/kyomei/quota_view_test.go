package main

// `kyomei quota` without --json is the operator's view (2026-12-03): each
// account's plan, a bar per window with where even use would stand, the reset
// both as a date and as a countdown, whether it needs a login, and which
// folders take it -- the running ones marked. The processes are a fake list:
// nothing here reads the operator's /proc.

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

func TestQuotaTextShowsPlanBarsCountdownLoginAndRunningFolders(t *testing.T) {
	store := quotaVault(t)
	if err := store.Update(context.Background(), func(st *vault.State) error {
		one := st.Accounts[0]
		one.OAuth = json.RawMessage(`{"accessToken":"x","expiresAt":1,"subscriptionType":"max","rateLimitTier":"default_claude_max_20x"}`)
		st.Upsert(one)
		st.Accounts[1].Quarantined = true
		st.RecordDelivery("/idle/claude", 1)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cachedReading(t, now.Add(-10*time.Minute))
	sessions := func() []platform.ClaudeSession {
		return []platform.ClaudeSession{
			{PID: 7, ConfigDir: "/jail/claude", WorkDir: "/work/zeo"},
			{PID: 8, ConfigDir: "/elsewhere/claude", WorkDir: "/work/other"},
		}
	}

	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), []string{"quota"}, &stdout, &stderr, deps{sessions: sessions})
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"a@example.invalid", "Max 20x",
		"5h:", "42%", "7d:", "61%",
		"┃", "━", // the bar and its even-use marker
		"in 2h 50m",     // 5h window: reset 3 h after a read 10 min ago
		"ahead of pace", // 61 % used two days into seven
		"read 10m ago",
		"home", "re-login needed", "kyomei add --email b@example.invalid",
		"● /work/zeo", "○ idle", "2 folders, 1 running",
		"outside kyomei", "/work/other",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestQuotaVerboseAddsEachFolderConfigDir(t *testing.T) {
	quotaVault(t)
	sessions := func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 7, ConfigDir: "/jail/claude", WorkDir: "/work/zeo"}}
	}
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), []string{"quota", "--verbose"}, &stdout, &stderr, deps{sessions: sessions})
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "● /work/zeo  (/jail/claude)") {
		t.Errorf("verbose output lacks the config dir:\n%s", out)
	}
}

func TestFolderLabelNamesTheDirectoryHoldingTheLogin(t *testing.T) {
	for _, c := range []struct{ dir, want string }{
		{"/h/.local/share/zeo/projects/zeo-workspace-7ef8/claude", "zeo-workspace-7ef8"},
		{"/h/.claude", "~/.claude"},
		{"/h/sandbox/run-1/home/.claude", "~/sandbox/run-1/home/.claude"},
		{"/srv/x", "/srv/x"},
	} {
		if got := folderLabel(c.dir, "/h"); got != c.want {
			t.Errorf("folderLabel(%q) = %q, want %q", c.dir, got, c.want)
		}
	}
}

func TestPlanLabelNamesTheTier(t *testing.T) {
	for _, c := range []struct {
		plan *planView
		want string
	}{
		{&planView{Subscription: "max", Tier: "default_claude_max_20x"}, "Max 20x"},
		{&planView{Subscription: "max", Tier: "default_claude_max_5x"}, "Max 5x"},
		{&planView{Subscription: "pro"}, "Pro"},
		{&planView{Tier: "something_new"}, "something_new"},
		{nil, ""},
	} {
		if got := planLabel(c.plan); got != c.want {
			t.Errorf("planLabel(%+v) = %q, want %q", c.plan, got, c.want)
		}
	}
}

func TestCountdownRoundsToTheTwoLargestUnits(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{6*24*time.Hour + 11*time.Hour + 20*time.Minute, "6d 11h"},
		{3*time.Hour + 5*time.Minute, "3h 5m"},
		{12 * time.Minute, "12m"},
		{20 * time.Second, "<1m"},
	} {
		if got := countdown(c.d); got != c.want {
			t.Errorf("countdown(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestUsageBarFillsAndMarksEvenUse(t *testing.T) {
	bar := usageBar(50, 25, 10)
	if got := []rune(bar); len(got) != 10 {
		t.Fatalf("bar %q has %d cells", bar, len(got))
	}
	if bar != "━━┃━━─────" {
		t.Errorf("usageBar(50, 25, 10) = %q", bar)
	}
	if got := usageBar(100, -1, 4); got != "━━━━" {
		t.Errorf("a full bar with no marker = %q", got)
	}
}

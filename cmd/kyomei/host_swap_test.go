package main

// C1 of docs/ACTIVE-AUTO-SWAP-PROPOSAL.md: the host's account is the active
// one, so an automatic swap that moves the host moves every folder following
// the active account too, as a `switch` does. In 0.9.0 the swap moved the host
// alone and the followers stayed on the full account.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

// writeQuotaCache seeds the usage cache with one fresh weekly reading per
// account, due again only in an hour, so `tick` decides from it and reads
// nothing from the network.
func writeQuotaCache(t *testing.T, weekly map[int]float64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "quota.json")
	t.Setenv("KYOMEI_QUOTA", path)
	now := time.Now()
	accounts := map[string]any{}
	for number, percent := range weekly {
		accounts[strconv.Itoa(number)] = map[string]any{
			"reading": map[string]any{
				"windows": []map[string]any{{"name": "seven_day", "percent": percent, "resetsAt": now.Add(72 * time.Hour)}},
				"readAt":  now, "extraUsage": "off",
			},
			"intervalSeconds": 180,
			"nextReadAt":      now.Add(time.Hour),
		}
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "accounts": accounts})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAnAutomaticSwapOfTheHostMovesTheFoldersFollowingIt(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	// Records the host's delivery of account 1: the swap moves only what it
	// knows it wrote.
	if code, _, stderr := runCLIWith(context.Background(), "switch", "1"); code != exitActed && code != exitNothing {
		t.Fatalf("switch 1 exit %d: %s", code, stderr)
	}
	follower, pinned := h.jail(t, "web"), h.jail(t, "api")
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", follower); code != exitActed {
		t.Fatalf("deliver exit %d: %s", code, stderr)
	}
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "1", "--config-dir", pinned); code != exitActed {
		t.Fatalf("deliver 1 exit %d: %s", code, stderr)
	}
	if code, _, stderr := runCLIWith(context.Background(), "policy", "--config-dir", h.configDir, "--weekly", "90"); code != exitActed {
		t.Fatalf("policy exit %d: %s", code, stderr)
	}
	writeQuotaCache(t, map[int]float64{1: 95, 2: 10})

	code, stdout, stderr := runCLIWith(context.Background(), "tick")
	if code != exitActed {
		t.Fatalf("tick exit %d: %s%s", code, stdout, stderr)
	}
	b := cliToken("sk-ant-oat01-", "b")
	if !holds(h.configDir, b) {
		t.Fatalf("the host was not swapped to 2: %s", stderr)
	}
	if !holds(follower, b) {
		t.Error("the folder following the active account stayed on the full account")
	}
	if !holds(pinned, cliToken("sk-ant-oat01-", "a")) {
		t.Error("the folder bound to 1 moved with the host")
	}
}

// The member's side of C1: the watch's team swap moves the host, and the
// folder following the active account goes with it. The rig runs the
// coordinator and the member on one vault, so the follower is served through
// that vault; what this proves is that the watch's swap pass, not only
// `tick`, moves the followers.
func TestATeamSwapOfTheHostMovesTheFoldersFollowingIt(t *testing.T) {
	r := newMemberRig(t)
	host := filepath.Join(t.TempDir(), "host-claude")
	if err := os.MkdirAll(host, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", host)
	if err := r.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "b", Email: "b@example.invalid", OAuth: cliOAuth("b")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := r.cli(context.Background(), "join", r.url, "--name", "ana")
	if code != exitActed {
		t.Fatalf("join exit %d: %s", code, stderr)
	}
	r.cli(context.Background(), "team", "approve", strings.TrimSpace(stdout), "--accounts", "1,2")
	if code, _, stderr := r.cli(context.Background(), "pull", "--account", "1"); code != exitActed {
		t.Fatalf("pull into the host exit %d: %s", code, stderr)
	}
	follower := filepath.Join(t.TempDir(), "web", "claude")
	if err := os.MkdirAll(follower, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := r.cli(context.Background(), "deliver", "--config-dir", follower); code != exitActed {
		t.Fatalf("deliver to the follower exit %d: %s", code, stderr)
	}
	if code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", host, "--five-hour", "90", "--pool", "team"); code != exitActed {
		t.Fatalf("policy exit %d: %s", code, stderr)
	}
	setUsage := func(one, two float64) {
		t.Helper()
		if err := r.coordinatorQuota.Update(context.Background(), func(c *quota.Cache) error {
			c.Record(1, usageOf(one), nil, time.Now())
			c.Record(2, usageOf(two), nil, time.Now())

			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	setUsage(91, 12)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		var out, errs bytes.Buffer
		runWith(ctx, []string{"pull", "--watch"}, &out, &errs, deps{secrets: r.secrets, keyringRetry: 20 * time.Millisecond, quota: ForbiddenUsageReader{t}, sessions: r.sessions})
	}()
	defer func() { cancel(); <-done }()

	b := cliToken("sk-ant-oat01-", "b")
	waitFor(t, "the host to move to account 2", func() bool { return holds(host, b) })
	waitFor(t, "the follower to move with the host", func() bool { return holds(follower, b) })
}

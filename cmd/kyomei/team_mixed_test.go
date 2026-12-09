package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

func (r *memberRig) mixed(t *testing.T) map[string]int {
	t.Helper()
	var state memberState
	raw, _ := os.ReadFile(r.memberFile)
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}

	return state.Mixed
}

// The schedule of section 6, on one folder: the team's account fills, the
// member's own has room, the folder moves to it; later the team's window has
// reset and the folder moves back. Opt-in, because it spends the member's own
// quota to cover the team's.
func TestAMixedFolderMovesBetweenTheTeamAndTheMembersOwnAccount(t *testing.T) {
	r := newMemberRig(t)
	// Account 2 is the member's own: in this machine's vault, not assigned.
	if err := r.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "b", Email: "b@example.invalid", OAuth: cliOAuth("b")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.joinApproved(t)
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}
	code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", r.jail, "--five-hour", "90", "--pool", "team,own")
	if code != exitActed || !strings.Contains(stderr, "own") {
		t.Fatalf("policy --pool team,own exit %d, and must say what mixing costs: %s", code, stderr)
	}
	if got := r.mixed(t); len(got) != 1 {
		t.Fatalf("mixed folders after the policy = %v", got)
	}

	// The member's own usage is read by the member's own kyomei.
	own := &quota.Store{Path: filepath.Join(os.Getenv("XDG_STATE_HOME"), "kyomei", "quota.json")}
	if os.Getenv("XDG_STATE_HOME") == "" {
		own.Path = filepath.Join(os.Getenv("HOME"), ".local", "state", "kyomei", "quota.json")
	}
	usage := func(team, mine float64) {
		t.Helper()
		if err := r.coordinatorQuota.Update(context.Background(), func(c *quota.Cache) error {
			c.Record(1, usageOf(team), nil, time.Now())

			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := own.Update(context.Background(), func(c *quota.Cache) error {
			c.Record(2, usageOf(mine), nil, time.Now())

			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	usage(40, 10)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var journal bytes.Buffer
	go func() {
		defer close(done)
		var stdout bytes.Buffer
		runWith(ctx, []string{"pull", "--watch"}, &stdout, &journal, deps{secrets: r.secrets, keyringRetry: 20 * time.Millisecond, quota: ForbiddenUsageReader{t}})
	}()
	defer func() {
		cancel()
		<-done
		if t.Failed() {
			t.Logf("the watch's journal:\n%s", journal.String())
		}
	}()

	teamToken, ownToken := cliToken("sk-ant-oat01-", "a"), cliToken("sk-ant-oat01-", "b")
	time.Sleep(400 * time.Millisecond)
	if !holds(r.jail, teamToken) {
		t.Fatal("the folder moved while the team's account was under the threshold")
	}

	// 13:10 -- the team's account reaches 91 %; the member's own is at 12 %.
	usage(91, 12)
	waitFor(t, "the folder to move to the member's own account", func() bool { return holds(r.jail, ownToken) })
	if got := r.mixed(t); got[r.jail] != 2 {
		t.Errorf("mixed after the move to the member's own = %v, want own account 2", got)
	}
	if state, _ := r.store.Read(); len(state.Deliveries) != 1 || state.Deliveries[0].ConfigDir != r.jail || state.Deliveries[0].Account != 2 {
		t.Errorf("the member's vault does not keep the folder on its own account: %+v", state.Deliveries)
	}
	// On the member's own account the team must leave the folder alone, a
	// renewal on the coordinator included.
	r.renewOnCoordinator(t, "n")
	time.Sleep(500 * time.Millisecond)
	if !holds(r.jail, ownToken) {
		t.Fatal("the team's watch wrote a folder that is on the member's own account")
	}

	// 17:40 -- the member's own reaches 95 %; the team's window has reset.
	if err := (&strategy.PolicyStore{Path: filepath.Join(os.Getenv("XDG_DATA_HOME"), "kyomei", "policy.json")}).Update(context.Background(), func(f *strategy.PolicyFile) error {
		entry := f.Dirs[r.jail]
		entry.LastSwapAt = time.Now().Add(-time.Hour) // hours later: past the cooldown
		f.Dirs[r.jail] = entry

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	usage(5, 95)
	waitFor(t, "the folder to move back to the team", func() bool { return holds(r.jail, cliToken("sk-ant-oat01-", "n")) })
	if got := r.mixed(t); got[r.jail] != 0 {
		t.Errorf("mixed after the move back = %v, want the folder on the team", got)
	}
	if state, _ := r.store.Read(); len(state.Deliveries) != 0 {
		t.Errorf("the member's own delivery outlived the move back to the team: %+v", state.Deliveries)
	}
}

func TestMixingIsRefusedWhereItCannotWork(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	// Not a team folder.
	if code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", r.jail, "--five-hour", "90", "--pool", "team,own"); code == exitActed {
		t.Errorf("mixing on a folder the team does not write was accepted: %s", stderr)
	}
	// The host's own Claude Code moves by `switch`, under its own rules.
	r.cli(context.Background(), "pull")
	host := filepath.Join(os.Getenv("HOME"), ".claude")
	if code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", host, "--five-hour", "90", "--pool", "team,own"); code == exitActed || !strings.Contains(stderr, "host") {
		t.Errorf("mixing on the host's own Claude Code exit %d: %s", code, stderr)
	}
}

// A deliver typed by hand still takes a mixed folder out of the team's hands
// for good, mixing included.
func TestAManualDeliverEndsTheMixing(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)
	r.cli(context.Background(), "policy", "--config-dir", r.jail, "--five-hour", "90", "--pool", "team,own")
	if code, _, stderr := r.cli(context.Background(), "deliver", "1", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("deliver exit %d: %s", code, stderr)
	}
	if got := r.mixed(t); len(got) != 0 {
		t.Errorf("mixed after a manual deliver = %v", got)
	}
}

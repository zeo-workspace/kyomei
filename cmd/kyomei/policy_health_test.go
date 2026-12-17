package main

// 0.9.2: what the first team member's machine showed on 2026-12-17. A folder
// following the active account also had a policy of its own, so its swap and
// its binding fought (abraop: swapped 2 -> 1 at 08:09 and again at 09:13,
// put back on the full account in between); the host had no policy, so the
// active account never swapped; ten policies sat on folders nothing served,
// with pools naming accounts removed days before; and `policy --list` said
// "account 0" for every team folder.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/strategy"
)

func TestAPolicyOnAFolderFollowingTheActiveAccountIsRefused(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	follower := h.jail(t, "web")
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", follower); code != exitActed {
		t.Fatalf("deliver exit %d: %s", code, stderr)
	}

	code, _, stderr := runCLIWith(context.Background(), "policy", "--config-dir", follower, "--weekly", "90")
	if code != exitError || !strings.Contains(stderr, "follows the active account") || !strings.Contains(stderr, h.configDir) {
		t.Errorf("policy on a follower: exit %d, %q; want 1 pointing at the host's policy", code, stderr)
	}
	// The host is the active account: a policy there is what moves a follower.
	if code, _, stderr := runCLIWith(context.Background(), "policy", "--config-dir", h.configDir, "--weekly", "90"); code != exitActed {
		t.Errorf("policy on the host: exit %d, %s", code, stderr)
	}
}

func TestBindingAFolderToTheActiveAccountDropsItsOwnPolicy(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	dir := h.jail(t, "api")
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "1", "--config-dir", dir); code != exitActed {
		t.Fatalf("deliver 1 exit %d: %s", code, stderr)
	}
	if code, _, stderr := runCLIWith(context.Background(), "policy", "--config-dir", dir, "--weekly", "90"); code != exitActed {
		t.Fatalf("policy exit %d: %s", code, stderr)
	}

	code, _, stderr := runCLIWith(context.Background(), "bind", "--config-dir", dir, "--active")
	if code != exitActed || !strings.Contains(stderr, "policy") {
		t.Fatalf("bind --active: exit %d, %q; want 0 saying the policy was dropped", code, stderr)
	}
	_, stdout, _ := runCLIWith(context.Background(), "policy", "--list", "--json")
	var got policyJSON
	_ = json.Unmarshal([]byte(stdout), &got)
	for _, d := range got.Dirs {
		if d.ConfigDir == dir {
			t.Errorf("the folder kept its own policy after following the active account: %+v", d)
		}
	}
}

// A policy written before 0.9.2 on a folder following the active account is
// left alone by the swap: the binding decides, as the host's swap moves it.
func TestTheSwapLeavesAFollowerWithAnOldPolicyToItsBinding(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
	follower := h.jail(t, "web")
	if code, _, stderr := runCLIWith(context.Background(), "deliver", "--config-dir", follower); code != exitActed {
		t.Fatalf("deliver exit %d: %s", code, stderr)
	}
	policies := filepath.Join(t.TempDir(), "policy.json")
	t.Setenv("KYOMEI_POLICY", policies)
	if err := (&strategy.PolicyStore{Path: policies}).Update(context.Background(), func(f *strategy.PolicyFile) error {
		f.Set(follower, strategy.Policy{Weekly: 90})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	writeQuotaCache(t, map[int]float64{1: 95, 2: 10})

	_, stdout, _ := runCLIWith(context.Background(), "tick", "--json")
	if !holds(follower, cliToken("sk-ant-oat01-", "a")) {
		t.Errorf("the follower was swapped away from the active account on its own:\n%s", stdout)
	}
	if !strings.Contains(stdout, "follows-active") {
		t.Errorf("the tick does not say why the follower was left alone:\n%s", stdout)
	}
}

func TestPolicyListNamesTheTeamSlot(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail, "--account", "1"); code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}
	if code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", r.jail, "--weekly", "90"); code != exitActed && code != exitNothing {
		t.Fatalf("policy exit %d: %s", code, stderr)
	}
	_, stdout, _ := r.cli(context.Background(), "policy", "--list")
	if !strings.Contains(stdout, "\tt1\t") || strings.Contains(stdout, "account 0") {
		t.Errorf("policy --list = %q; want the team slot t1", stdout)
	}
}

func TestStatusNamesWhatKeepsTheTeamSwapFromWorking(t *testing.T) {
	r := newMemberRig(t)
	host := filepath.Join(t.TempDir(), "host-claude")
	if err := os.MkdirAll(host, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", host)
	r.joinApproved(t)
	if code, _, stderr := r.cli(context.Background(), "pull", "--account", "1"); code != exitActed {
		t.Fatalf("pull into the host exit %d: %s", code, stderr)
	}
	markWatchPass(t, time.Now())

	// A policy on a folder nothing serves, with a pool naming accounts gone.
	stray := filepath.Join(t.TempDir(), "stray", "claude")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	policies := filepath.Join(t.TempDir(), "policy.json")
	t.Setenv("KYOMEI_POLICY", policies)
	if err := (&strategy.PolicyStore{Path: policies}).Update(context.Background(), func(f *strategy.PolicyFile) error {
		f.Set(stray, strategy.Policy{Weekly: 90, Pool: []int{7, 8}})

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := r.cli(context.Background(), "status", "--json")
	if code != exitActed {
		t.Fatalf("status: exit %d, want 0 (a notice is not a failure): %s", code, stderr)
	}
	var view struct {
		Notices []string `json:"notices"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("status --json = %s (%v)", stdout, err)
	}
	all := strings.Join(view.Notices, "\n")
	for _, want := range []string{
		"kyomei policy --config-dir " + host, // the active account never swaps
		stray + " does nothing",              // nothing serves the folder
		"kyomei bind --config-dir " + stray + " --active",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("notices lack %q:\n%s", want, all)
		}
	}
	if _, stdout, _ = r.cli(context.Background(), "status"); !strings.Contains(stdout, "notice") {
		t.Errorf("plain status shows no notice:\n%s", stdout)
	}
}

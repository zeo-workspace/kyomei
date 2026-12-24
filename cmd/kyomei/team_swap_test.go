package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ForbiddenUsageReader fails the test when the member reads usage itself:
// N members polling one hot account is how a 429 starts, so a member's only
// source for a team account's usage is the coordinator.
type ForbiddenUsageReader struct{ t *testing.T }

func (r ForbiddenUsageReader) Read(context.Context, string) (quota.Reading, error) {
	r.t.Error("the member called the usage endpoint for a team account")

	return quota.Reading{}, errors.New("forbidden in this test")
}

func usageOf(percent float64) quota.Reading {
	return quota.Reading{Windows: []quota.Window{{Name: "five_hour", Percent: percent, ResetsAt: time.Now().Add(2 * time.Hour)}}, ExtraState: quota.ExtraOff, ReadAt: time.Now()}
}

// The swap the proposal describes: the folder's team account crosses the
// threshold, another assigned account has room, and the folder is rewritten
// with that one -- all from the coordinator's numbers.
func TestATeamFolderSwapsToAnotherAssignedAccount(t *testing.T) {
	r := newMemberRig(t)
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
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail, "--account", "1"); code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}
	if code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", r.jail, "--five-hour", "90", "--pool", "team"); code != exitActed {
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
	setUsage(40, 10)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var watchErr bytes.Buffer
	go func() {
		defer close(done)
		var stdout bytes.Buffer
		runWith(ctx, []string{"pull", "--watch"}, &stdout, &watchErr, deps{secrets: r.secrets, keyringRetry: 20 * time.Millisecond, quota: ForbiddenUsageReader{t}, sessions: r.sessions})
	}()
	defer func() { cancel(); <-done }()

	// Under the threshold: the folder stays on account 1.
	time.Sleep(400 * time.Millisecond)
	if !holds(r.jail, cliToken("sk-ant-oat01-", "a")) {
		t.Fatal("the folder moved while its account was under the threshold")
	}
	// Over it, but on hold: the watch leaves the folder where it is.
	mustRun(t, "hold", "--config-dir", r.jail, "--for", "1h")
	setUsage(91, 12)
	time.Sleep(700 * time.Millisecond)
	if !holds(r.jail, cliToken("sk-ant-oat01-", "a")) {
		t.Fatal("the watch moved a folder on hold")
	}
	mustRun(t, "hold", "--config-dir", r.jail, "--off")
	waitFor(t, "the folder to move to account 2", func() bool { return holds(r.jail, cliToken("sk-ant-oat01-", "b")) })
	// The badge is written first and the folder map a moment later.
	waitFor(t, "the folder map to name account 2", func() bool { return r.folders(t)[r.jail] == 2 })
	cancel()
	<-done
	if !strings.Contains(watchErr.String(), `"window":"five_hour"`) {
		t.Errorf("the journal does not say which window caused the swap:\n%s", watchErr.String())
	}
}

// One assigned account: nothing to swap to, and the command says so instead
// of accepting a policy that can never act.
func TestAPolicyOnATeamFolderWithOneAccountSaysThereIsNothingToSwapTo(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)
	code, _, stderr := r.cli(context.Background(), "policy", "--config-dir", r.jail, "--five-hour", "90")
	if code != exitActed || !strings.Contains(stderr, "one team account") {
		t.Errorf("policy exit %d, and must say there is nothing to swap to: %s", code, stderr)
	}
}

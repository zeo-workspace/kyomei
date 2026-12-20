package main

// ROADMAP 1.3 and 1.8: an account nobody uses is renewed by the timer, and a
// login about to end is said before it does.

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// rotatingRenewer stands in for the token endpoint; until is the login's end
// it answers, zero for an answer that does not say.
type rotatingRenewer struct {
	now, until time.Time
	calls      int
}

func (r *rotatingRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	r.calls++
	fill := strings.Repeat("r", r.calls)

	return refresh.Grant{
		AccessToken: cliToken("sk-ant-oat01-", fill), RefreshToken: cliToken("sk-ant-ort01-", fill),
		ExpiresAt: r.now.Add(8 * time.Hour), LoginExpiresAt: r.until,
	}, nil
}

type emptyUsage struct{}

func (emptyUsage) Read(context.Context, string) (quota.Reading, error) {
	return quota.Reading{ReadAt: time.Now()}, nil
}

type loginRig struct {
	h        *cliHost
	now      time.Time
	renewer  *rotatingRenewer
	notifier *FakeNotifier
}

func newLoginRig(t *testing.T) *loginRig {
	t.Helper()
	h := newCLIHost(t, false)
	h.seedTwo(t)
	writeQuotaCache(t, nil)
	now := time.Now().Truncate(time.Second)

	return &loginRig{h: h, now: now, renewer: &rotatingRenewer{now: now}, notifier: &FakeNotifier{}}
}

func (r *loginRig) run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	r.renewer.now = r.now
	code := runWith(context.Background(), args, &stdout, &stderr, deps{
		notifier: r.notifier, renewer: r.renewer, quota: emptyUsage{}, now: func() time.Time { return r.now },
	})

	return code, stdout.String(), stderr.String()
}

func (r *loginRig) setLoginEnd(t *testing.T, number int, until time.Time) {
	t.Helper()
	if err := r.h.store.Update(context.Background(), func(st *vault.State) error {
		block, err := credential.WithLoginExpiry(st.Accounts[number-1].OAuth, until.UnixMilli())
		st.Accounts[number-1].OAuth = block

		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The timer reads every account's usage, and renews a token about to end to
// do so. No folder holds these two, and one of them is disabled.
func TestTheTimerRenewsAccountsNoFolderUses(t *testing.T) {
	r := newLoginRig(t)
	mustRun(t, "disable", "2")
	r.now = r.now.Add(9 * time.Hour)
	if code, _, stderr := r.run("tick"); code != exitActed {
		t.Fatalf("tick exit %d: %s", code, stderr)
	}
	state, _ := r.h.store.Read()
	for _, account := range state.Accounts {
		if account.LastRenewedAt == nil || !account.LastRenewedAt.Equal(r.now) {
			t.Errorf("account %d was not renewed (%v)", account.Number, account.LastRenewedAt)
		}
	}
}

func TestALoginAboutToEndIsSaidOnceADay(t *testing.T) {
	r := newLoginRig(t)
	end := r.now.Add(10 * 24 * time.Hour)
	r.setLoginEnd(t, 2, end)
	r.run("tick")
	if len(r.notifier.notices) != 0 {
		t.Fatalf("notices ten days early: %+v", r.notifier.notices)
	}

	r.now = end.Add(-70 * time.Hour)
	r.run("tick")
	r.now = r.now.Add(time.Minute)
	r.run("tick")
	if n := r.notifier.notices; len(n) != 1 || n[0].Account != 2 || n[0].Reason != platform.ReasonLoginExpiring {
		t.Fatalf("notices = %+v, want one, for account 2", n)
	}
	_, stdout, _ := r.run("list")
	if strings.Count(stdout, "login ends") != 1 {
		t.Errorf("list does not mark the one account:\n%s", stdout)
	}
	if _, stdout, _ = r.run("list", "--json"); !strings.Contains(stdout, `"loginExpiresAt": "`+end.UTC().Format(time.RFC3339)+`"`) {
		t.Errorf("list --json has no loginExpiresAt:\n%s", stdout)
	}
}

// What the endpoint says about the new login replaces what the old one said.
func TestARenewalThatMovesTheLoginsEndIsFollowed(t *testing.T) {
	r := newLoginRig(t)
	r.setLoginEnd(t, 1, r.now.Add(24*time.Hour))
	r.renewer.until = r.now.Add(30 * 24 * time.Hour)
	if code, _, stderr := r.run("renew", "1"); code != exitActed {
		t.Fatalf("renew exit %d: %s", code, stderr)
	}
	r.run("tick")
	if len(r.notifier.notices) != 0 {
		t.Errorf("a login good for a month was reported: %+v", r.notifier.notices)
	}
}

// A renewal that works after the date proves the date wrong: an answer that
// carries none must not leave a notice repeating for ever.
func TestADateARenewalOutlivedIsNotBelieved(t *testing.T) {
	r := newLoginRig(t)
	r.setLoginEnd(t, 1, r.now.Add(-time.Hour))
	if code, _, stderr := r.run("renew", "1"); code != exitActed {
		t.Fatalf("renew exit %d: %s", code, stderr)
	}
	r.run("tick")
	if len(r.notifier.notices) != 0 {
		t.Errorf("notices = %+v", r.notifier.notices)
	}
}

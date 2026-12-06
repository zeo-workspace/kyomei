package coordinator

// The first switch must not adopt the host's login while a running Claude
// Code reads it (2026-12-01 probe, 3159d82): that session keeps renewing its
// own copy of the single-use refresh token, so the vault and the session would
// share one, and whichever renews second loses the account.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

func TestKeyringSwitchRefusesToAdoptAHostLoginARunningSessionHolds(t *testing.T) {
	sf := newSwitchFixture(t)
	sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	sf.writeHost(t, hostCreds(fullOAuth("x", testNow.Add(3*time.Hour))), hostGlobal(identityOf("acct-x", "x@example.invalid")))
	sf.keyring.Sessions = func() []platform.ClaudeSession {
		return []platform.ClaudeSession{
			{PID: 4242, ConfigDir: sf.target.ConfigDir + "/", WorkDir: "/work"},
			{PID: 7, ConfigDir: "/jail/claude", WorkDir: "/work"},
		}
	}
	snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())
	accounts := len(sf.state(t).Accounts)

	_, err := sf.keyring.Switch(context.Background(), "a@example.invalid", sf.target)
	if !errors.Is(err, ErrHostLoginInUse) {
		t.Fatalf("err = %v, want ErrHostLoginInUse", err)
	}
	if !strings.Contains(err.Error(), "4242") {
		t.Errorf("the refusal does not name the holding PID: %v", err)
	}
	if strings.Contains(err.Error(), " 7") {
		t.Errorf("the refusal names a session of another directory: %v", err)
	}
	requireUnchanged(t, "a refused adoption", snap)
	if got := len(sf.state(t).Accounts); got != accounts {
		t.Errorf("the vault gained %d accounts on a refused adoption", got-accounts)
	}
	if got := deliveriesTo(sf.state(t), sf.target.ConfigDir); len(got) != 0 {
		t.Errorf("a refused switch recorded a host delivery: %v", got)
	}
}

func TestKeyringSwitchRewritesABadgeWhileASessionRuns(t *testing.T) {
	sf := newSwitchFixture(t)
	a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	b := sf.seed(t, "acct-b", "b@example.invalid", "b", 8*time.Hour)
	sf.writeHost(t, hostCreds(badgeOf(t, a.OAuth)), hostGlobal(a.Identity))
	sf.recordDelivery(t, sf.target.ConfigDir, a.Number)
	sf.keyring.Sessions = func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 4242, ConfigDir: sf.target.ConfigDir}}
	}

	got, err := sf.keyring.Switch(context.Background(), "b@example.invalid", sf.target)
	if err != nil {
		t.Fatalf("a badge-to-badge switch beside a running session failed: %v", err)
	}
	if got.Account != b.Number {
		t.Errorf("switched to %d, want %d", got.Account, b.Number)
	}
}

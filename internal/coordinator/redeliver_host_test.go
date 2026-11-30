package coordinator

// Story 003, task 3.1 -- Redeliver keeps the host badge fresh through the same
// locked sequence (R6.2; Reviewer H1, H2, M1).
//
// A stored Delivery{ConfigDir: ~/.claude} must resolve back to the HOST layout
// -- ~/.claude.json and ~/.claude.json.lock -- through ResolveTarget with the
// Keyring's Getenv and Home, never to <dir>/.claude.json as a jail does.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

// hostDelivered leaves the host as a previous `kyomei switch` would: A's badge
// in ~/.claude/.credentials.json, A's identity in ~/.claude.json, and the
// delivery recorded under ~/.claude.
func hostDelivered(t *testing.T, expiresIn time.Duration) (*switchFixture, int) {
	t.Helper()
	sf := newSwitchFixture(t)
	a := sf.seed(t, "acct-a", "a@example.invalid", "a", expiresIn)
	sf.writeHost(t, hostCreds(badgeOf(t, a.OAuth)), hostGlobal(a.Identity))
	sf.recordDelivery(t, sf.target.ConfigDir, a.Number)

	return sf, a.Number
}

func TestRedeliverHostRewritesTheHostBadgeAfterARenewal(t *testing.T) {
	sf, number := hostDelivered(t, 8*time.Hour)
	ctx := context.Background()
	globalBefore := readDoc(t, sf.globalPath())

	// The account is renewed elsewhere: the host's access token is now revoked.
	if _, err := sf.keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	renewed := vaultTokens(t, accountByUUID(sf.state(t), "acct-a"))

	n, err := sf.keyring.Redeliver(ctx)
	if err != nil {
		t.Fatalf("Redeliver: %v", err)
	}
	if n != 1 {
		t.Errorf("rewrote %d, want 1 (the host)", n)
	}
	got := liveTokens(t, sf.credsPath())
	if got.AccessToken != renewed.AccessToken || got.RefreshToken != "" {
		t.Error("the host still holds the revoked access token, or received a refresh token")
	}
	if _, err := os.Stat(filepath.Join(sf.home, ".claude", ".claude.json")); !os.IsNotExist(err) {
		t.Error("the host delivery was resolved as a jail: an identity file was written inside ~/.claude")
	}
	globalAfter := readDoc(t, sf.globalPath())
	for _, key := range globalBefore.Keys() {
		if !sameJSON(t, globalAfter[key], globalBefore[key]) {
			t.Errorf("~/.claude.json key %q changed across a same-account redelivery", key)
		}
	}
	if _, ok := globalAfter[credential.IdentityKey]; !ok {
		t.Error("~/.claude.json lost its oauthAccount")
	}
	if got := deliveriesTo(sf.state(t), sf.target.ConfigDir); len(got) != 1 || got[0] != number {
		t.Errorf("host deliveries = %v, want [%d] kept", got, number)
	}
	for _, l := range sf.lockPaths() {
		if pathExists(l) {
			t.Errorf("lock %s left behind", l)
		}
	}
}

// GOTCHA renewal revokes the previous token: every delivery of the renewed
// account, the host and a jail, is rewritten in the same pass.
func TestRedeliverHostAndAJailOfTheSameAccountInOnePass(t *testing.T) {
	sf, number := hostDelivered(t, 8*time.Hour)
	ctx := context.Background()
	jail := filepath.Join(sf.root, "jail", "claude")
	if _, err := sf.keyring.Deliver(ctx, "1", jail); err != nil {
		t.Fatal(err)
	}
	if _, err := sf.keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	renewed := vaultTokens(t, accountByUUID(sf.state(t), "acct-a"))

	n, err := sf.keyring.Redeliver(ctx)
	if err != nil {
		t.Fatalf("Redeliver: %v", err)
	}
	if n != 2 {
		t.Errorf("rewrote %d, want 2 (host and jail)", n)
	}
	if liveTokens(t, sf.credsPath()).AccessToken != renewed.AccessToken {
		t.Error("the host was left on the revoked token")
	}
	if badgeTokens(t, jail).AccessToken != renewed.AccessToken {
		t.Error("the jail was left on the revoked token")
	}
	if _, err := os.Stat(filepath.Join(sf.home, ".claude", ".claude.json")); !os.IsNotExist(err) {
		t.Error("an identity file was written inside ~/.claude")
	}
	st := sf.state(t)
	if got := deliveriesTo(st, sf.target.ConfigDir); len(got) != 1 || got[0] != number {
		t.Errorf("host deliveries = %v, want [%d]", got, number)
	}
	if got := deliveriesTo(st, jail); len(got) != 1 || got[0] != number {
		t.Errorf("jail deliveries = %v, want [%d]", got, number)
	}
}

// A host badge under an hour is renewed -- before the host's locks are taken
// -- and rewritten.
func TestRedeliverHostRenewsAnExpiringHostBadgeBeforeTheLocks(t *testing.T) {
	sf, _ := hostDelivered(t, 20*time.Minute)
	observer := &LockObservingRenewer{locks: sf.lockPaths(), inner: &CountingRenewer{}}
	sf.keyring.Renewal.Renewer = observer

	n, err := sf.keyring.Redeliver(context.Background())
	if err != nil {
		t.Fatalf("Redeliver: %v", err)
	}
	if n != 1 || observer.inner.calls.Load() != 1 {
		t.Fatalf("rewrote %d after %d renewals, want 1 and 1", n, observer.inner.calls.Load())
	}
	if observer.sawLock.Load() {
		t.Error("the renewal ran while a host lock was held")
	}
	renewed := vaultTokens(t, accountByUUID(sf.state(t), "acct-a"))
	if liveTokens(t, sf.credsPath()).AccessToken != renewed.AccessToken {
		t.Error("the host did not receive the renewed badge")
	}
	if _, err := os.Stat(filepath.Join(sf.home, ".claude", ".claude.json")); !os.IsNotExist(err) {
		t.Error("an identity file was written inside ~/.claude")
	}
}

package coordinator

// The one-year token as a vault account (ROADMAP 3.13; operator, 2026-12-07). The probe of
// 2026-12-06 (docs/briefing/scripts/setup-token-badge-probe) showed Claude Code takes it as a
// badge and swaps it in place; what it cannot do is renew, name its owner, or read its usage.
// Hostile halves first: anything that is not a setup token is refused; a second add of the
// same token is not a second account; nothing ever tries to renew it or read its usage.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

func TestAddSetupTokenStoresALongLivedAccountWithNoRefreshToken(t *testing.T) {
	f := newFixture(t)
	tok := token("sk-ant-oat01-", "L")

	account, created, err := f.keyring.AddSetupToken(context.Background(), tok, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if !created || !account.LongLived || account.HasRefreshToken() || account.Alias != "ci" {
		t.Fatalf("stored = %+v (created %v), want a new long-lived slot without a refresh token", account, created)
	}
	if got := accessTokenIn(account.OAuth); got != tok {
		t.Errorf("access token not kept")
	}
	left, err := f.keyring.Renewal.Remaining(account.OAuth)
	if err != nil || left != SetupTokenLife {
		t.Errorf("remaining = %s, %v; want %s from the day it was added", left, err, SetupTokenLife)
	}
}

func TestAddingTheSameSetupTokenTwiceKeepsOneSlot(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tok := token("sk-ant-oat01-", "L")
	first, _, err := f.keyring.AddSetupToken(ctx, tok, "")
	if err != nil {
		t.Fatal(err)
	}
	again, created, err := f.keyring.AddSetupToken(ctx, tok, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if created || again.Number != first.Number || again.Alias != "ci" {
		t.Errorf("second add = %+v (created %v), want slot %d renamed", again, created, first.Number)
	}
	state, _ := f.keyring.Store.Read()
	if len(state.Accounts) != 1 {
		t.Errorf("%d accounts, want 1", len(state.Accounts))
	}
}

func TestAddSetupTokenRefusesWhatIsNotOne(t *testing.T) {
	f := newFixture(t)
	for name, bad := range map[string]string{
		"empty":           "",
		"a refresh token": token("sk-ant-ort01-", "r"),
		"an api key":      token("sk-ant-api03-", "k"),
		"too short":       "sk-ant-oat01-abc",
		"with a space":    token("sk-ant-oat01-", "L")[:40] + " x" + token("sk-ant-oat01-", "L")[42:],
	} {
		if _, _, err := f.keyring.AddSetupToken(context.Background(), bad, ""); !errors.Is(err, ErrNotASetupToken) {
			t.Errorf("%s: err = %v, want ErrNotASetupToken", name, err)
		}
	}
	state, _ := f.keyring.Store.Read()
	if len(state.Accounts) != 0 {
		t.Errorf("a refused token left %d accounts", len(state.Accounts))
	}
}

func TestALongLivedAccountIsDeliveredWithoutARenewal(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tok := token("sk-ant-oat01-", "L")
	if _, _, err := f.keyring.AddSetupToken(ctx, tok, ""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.root, "project", "claude")

	if _, err := f.keyring.Deliver(ctx, "1", dir); err != nil {
		t.Fatal(err)
	}
	if got := badgeTokens(t, dir); got.AccessToken != tok || got.RefreshToken != "" {
		t.Errorf("badge carries %+v, want the setup token and no refresh token", got)
	}
	if n := f.renewer.calls.Load(); n != 0 {
		t.Errorf("%d renewals; a setup token is never renewed", n)
	}
}

func TestPollQuotaLeavesALongLivedAccountUnread(t *testing.T) {
	f, endpoint := quotaFixture(t, 8*time.Hour)
	ctx := context.Background()
	if _, _, err := f.keyring.AddSetupToken(ctx, token("sk-ant-oat01-", "L"), ""); err != nil {
		t.Fatal(err)
	}

	polled, err := f.keyring.PollQuota(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var skipped string
	for _, p := range polled {
		if p.Account == 2 {
			skipped = p.Skipped
		}
	}
	if skipped != "long-lived" || endpoint.calls() != 1 {
		t.Errorf("account 2 skipped %q after %d reads; the usage endpoint refuses a setup token (probe E4)", skipped, endpoint.calls())
	}
}

// The badge Claude Code reads must stay a badge: the setup token is the access token, and
// credential.Badge strips nothing it needs.
func TestASetupTokenBadgeIsAnOrdinaryBadge(t *testing.T) {
	f := newFixture(t)
	account, _, err := f.keyring.AddSetupToken(context.Background(), token("sk-ant-oat01-", "L"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := credential.Badge(account.OAuth); err != nil {
		t.Errorf("Badge: %v", err)
	}
}

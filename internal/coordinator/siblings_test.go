package coordinator

// A renewal revokes the account's previous access token (live probe
// 2026-11-28), so a Deliver that renews must not leave the account's other
// directories holding the revoked one until the next timer tick.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/vault"
)

// expireAccount moves account number's access token to expire in left.
func (f *fixture) expireAccount(t *testing.T, number int, left time.Duration) {
	t.Helper()
	if err := f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		a, err := st.Resolve(strconv.Itoa(number))
		if err != nil {
			return err
		}
		tokens, err := credential.ReadTokens(a.OAuth)
		if err != nil {
			return err
		}
		tokens.ExpiresAtMillis = testNow.Add(left).UnixMilli()
		a.OAuth, err = credential.WithTokens(a.OAuth, tokens)

		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// seedSecond stores a second account, b, whose token is close to expiry.
func (f *fixture) seedSecond(t *testing.T) {
	t.Helper()
	block, _ := json.Marshal(map[string]any{
		"accessToken":  token("sk-ant-oat01-", "b"),
		"refreshToken": token("sk-ant-ort01-", "b"),
		"expiresAt":    testNow.Add(8 * time.Hour).UnixMilli(),
	})
	if err := f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-2", OAuth: block})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeliverThatRenewsRewritesTheAccountsOtherDirectories(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.keyring.Adopt(ctx, f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	f.seedSecond(t)
	a := filepath.Join(f.root, "a", "claude")
	b := filepath.Join(f.root, "b", "claude")
	other := filepath.Join(f.root, "other", "claude")
	for _, d := range []string{a, b} {
		if _, err := f.keyring.Deliver(ctx, "1", d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.keyring.Deliver(ctx, "2", other); err != nil {
		t.Fatal(err)
	}
	f.expireAccount(t, 1, 20*time.Minute)
	f.expireAccount(t, 2, 20*time.Minute)
	otherBefore, _ := os.ReadFile(filepath.Join(other, ".credentials.json"))

	c := filepath.Join(f.root, "c", "claude")
	delivered, err := f.keyring.Deliver(ctx, "1", c)
	if err != nil {
		t.Fatal(err)
	}
	if f.renewer.calls.Load() != 1 {
		t.Fatalf("renewals = %d, want 1: only the delivered account", f.renewer.calls.Load())
	}
	if delivered.Redelivered != 2 || delivered.Siblings != nil {
		t.Errorf("redelivered %d (%v), want 2", delivered.Redelivered, delivered.Siblings)
	}
	renewed := badgeTokens(t, c).AccessToken
	for _, d := range []string{a, b} {
		if got := badgeTokens(t, d); got.AccessToken != renewed || got.RefreshToken != "" {
			t.Errorf("%s holds the revoked access token, or a refresh token", d)
		}
	}
	if otherAfter, _ := os.ReadFile(filepath.Join(other, ".credentials.json")); !bytes.Equal(otherBefore, otherAfter) {
		t.Error("another account's directory was rewritten")
	}
}

func TestDeliverWithoutARenewalLeavesTheOtherDirectoriesAlone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.keyring.Adopt(ctx, f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(f.root, "a", "claude")
	if _, err := f.keyring.Deliver(ctx, "1", a); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(a, ".credentials.json"))

	delivered, err := f.keyring.Deliver(ctx, "1", filepath.Join(f.root, "b", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Redelivered != 0 || f.renewer.calls.Load() != 0 {
		t.Errorf("redelivered %d after %d renewals, want 0 and 0", delivered.Redelivered, f.renewer.calls.Load())
	}
	if after, _ := os.ReadFile(filepath.Join(a, ".credentials.json")); !bytes.Equal(before, after) {
		t.Error("a directory was rewritten without a renewal")
	}
}

func TestASiblingThatVanishedIsForgottenNotAFailure(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.keyring.Adopt(ctx, f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(f.root, "gone", "claude")
	if _, err := f.keyring.Deliver(ctx, "1", gone); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Dir(gone))
	f.expireAccount(t, 1, 20*time.Minute)

	c := filepath.Join(f.root, "c", "claude")
	delivered, err := f.keyring.Deliver(ctx, "1", c)
	if err != nil || delivered.Siblings != nil || delivered.Redelivered != 0 {
		t.Fatalf("deliver = %+v, %v", delivered, err)
	}
	state, _ := f.keyring.Store.Read()
	if len(state.Deliveries) != 1 || state.Deliveries[0].ConfigDir != c {
		t.Errorf("deliveries = %+v, want only c", state.Deliveries)
	}
}

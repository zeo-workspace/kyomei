package coordinator

// A folder somebody logged in to by hand holds the only copy of that login's
// refresh token. `deliver` used to write its badge over it.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
)

func (f *fixture) loginAs(t *testing.T, name, uuid, fill string, expiresIn time.Duration) string {
	t.Helper()
	dir := f.login(t, name, expiresIn)
	writeJSON(t, filepath.Join(dir, ".credentials.json"), map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": token("sk-ant-oat01-", fill), "refreshToken": token("sk-ant-ort01-", fill),
		"expiresAt": testNow.Add(expiresIn).UnixMilli(),
	}})
	writeJSON(t, filepath.Join(dir, ".claude.json"), map[string]any{
		"oauthAccount": map[string]any{"accountUuid": uuid, "emailAddress": uuid + "@example.invalid"},
	})

	return dir
}

func (f *fixture) vaultTokens(t *testing.T, ref string) credential.Tokens {
	t.Helper()
	state, err := f.keyring.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	account, err := state.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := credential.ReadTokens(account.OAuth)
	if err != nil {
		t.Fatal(err)
	}

	return tokens
}

func TestDeliverKeepsTheLoginItReplaces(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.keyring.Adopt(ctx, f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	dir := f.loginAs(t, "project", "acct-own", "o", 6*time.Hour)

	delivered, err := f.keyring.Deliver(ctx, "1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !delivered.KeptLogin || delivered.Adopted == nil || *delivered.Adopted != 2 {
		t.Fatalf("delivered = %+v, want the login kept as account 2", delivered)
	}
	if got := f.vaultTokens(t, "2").RefreshToken; got != token("sk-ant-ort01-", "o") {
		t.Error("the folder's refresh token is not in the vault")
	}
	if got := badgeTokens(t, dir); got.RefreshToken != "" || got.AccessToken != token("sk-ant-oat01-", "a") {
		t.Error("the folder does not hold account 1's badge")
	}
}

// A new /login of the very account the folder takes: the vault takes the newer
// one and the badge comes from it.
func TestDeliverOverANewerLoginOfTheSameAccountUsesIt(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.keyring.Adopt(ctx, f.login(t, "scratch", 4*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	dir := f.loginAs(t, "project", "acct-1", "n", 8*time.Hour)

	delivered, err := f.keyring.Deliver(ctx, "1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !delivered.KeptLogin || delivered.Adopted != nil {
		t.Errorf("delivered = %+v, want kept in its own slot", delivered)
	}
	if f.vaultTokens(t, "1").RefreshToken != token("sk-ant-ort01-", "n") || badgeTokens(t, dir).AccessToken != token("sk-ant-oat01-", "n") {
		t.Error("the vault or the badge is still the older login")
	}
	if !delivered.ExpiresAt.Equal(testNow.Add(8 * time.Hour)) {
		t.Errorf("expiresAt = %s, want the written badge's", delivered.ExpiresAt)
	}
}

// A session running on that login would go on renewing its copy: the delivery
// is refused, and neither the folder nor the vault changes.
func TestDeliverLeavesALoginInUseAlone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, _, err := f.keyring.Adopt(ctx, f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	dir := f.loginAs(t, "project", "acct-own", "o", 6*time.Hour)
	f.keyring.Sessions = func() []platform.ClaudeSession { return []platform.ClaudeSession{{PID: 7, ConfigDir: dir}} }

	if _, err := f.keyring.Deliver(ctx, "1", dir); !errors.Is(err, ErrHostLoginInUse) {
		t.Fatalf("err = %v, want ErrHostLoginInUse", err)
	}
	state, _ := f.keyring.Store.Read()
	if badgeTokens(t, dir).RefreshToken != token("sk-ant-ort01-", "o") || len(state.Accounts) != 1 || len(state.Deliveries) != 0 {
		t.Error("a refused delivery changed something")
	}
}

package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

func token(prefix, fill string) string { return prefix + strings.Repeat(fill, 95) }

var testNow = time.UnixMilli(1_900_000_000_000)

// CountingRenewer stands in for the token endpoint and rotates on each call.
type CountingRenewer struct{ calls atomic.Int32 }

func (r *CountingRenewer) Renew(_ context.Context, _ string) (refresh.Grant, error) {
	n := r.calls.Add(1)

	return refresh.Grant{
		AccessToken:  token("sk-ant-oat01-", string(rune('k'+n))),
		RefreshToken: token("sk-ant-ort01-", string(rune('k'+n))),
		ExpiresAt:    testNow.Add(8 * time.Hour),
	}, nil
}

type fixture struct {
	keyring *Keyring
	renewer *CountingRenewer
	root    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	store := vault.New(platform.Paths{VaultFile: filepath.Join(root, "data", "v.json"), KeyFile: filepath.Join(root, "cfg", "key")})
	renewer := &CountingRenewer{}

	return &fixture{
		keyring: &Keyring{Store: store, Renewal: &refresh.Renewal{Store: store, Renewer: renewer, Now: func() time.Time { return testNow }}},
		renewer: renewer,
		root:    root,
	}
}

// login writes what `claude auth login` leaves in a configuration directory.
func (f *fixture) login(t *testing.T, name string, expiresIn time.Duration) string {
	t.Helper()
	dir := filepath.Join(f.root, name, "claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	creds := map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken":  token("sk-ant-oat01-", "a"),
			"refreshToken": token("sk-ant-ort01-", "a"),
			"expiresAt":    testNow.Add(expiresIn).UnixMilli(),
			"scopes":       []string{"user:inference", "user:profile"},
		},
		"mcpOAuth": map[string]any{"figma": map[string]any{"k": "v"}},
	}
	settings := map[string]any{
		"oauthAccount":           map[string]any{"accountUuid": "acct-1", "emailAddress": "op@example.invalid"},
		"hasCompletedOnboarding": true,
	}
	writeJSON(t, filepath.Join(dir, ".credentials.json"), creds)
	writeJSON(t, filepath.Join(dir, ".claude.json"), settings)

	return dir
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readDoc(t *testing.T, path string) credential.Document {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := credential.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	return doc
}

func badgeTokens(t *testing.T, dir string) credential.Tokens {
	t.Helper()
	block, err := credential.Account(readDoc(t, filepath.Join(dir, ".credentials.json")))
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		t.Fatal(err)
	}

	return tokens
}

func TestAddFromAScratchLoginKeepsTheRefreshTokenInTheVaultOnly(t *testing.T) {
	f := newFixture(t)
	scratch := f.login(t, "scratch", 8*time.Hour)
	stored, created, err := f.keyring.Adopt(context.Background(), scratch, "work", false)
	if err != nil {
		t.Fatal(err)
	}
	if !created || stored.Number != 1 || stored.Email != "op@example.invalid" || stored.Alias != "work" {
		t.Errorf("stored = %+v", stored)
	}
	state, _ := f.keyring.Store.Read()
	if len(state.Deliveries) != 0 {
		t.Error("a scratch login was recorded as a delivery")
	}
}

func TestDeliverWritesABadgeAndKeepsTheDirectorysOwnKeys(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}

	jail := filepath.Join(f.root, "jail", "claude")
	_ = os.MkdirAll(jail, 0o700)
	writeJSON(t, filepath.Join(jail, ".credentials.json"), map[string]any{"mcpOAuth": map[string]any{"own": 1}})
	writeJSON(t, filepath.Join(jail, ".claude.json"), map[string]any{"projects": map[string]any{"/p": map[string]any{}}})

	delivered, err := f.keyring.Deliver(context.Background(), "op@example.invalid", jail)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 1 || f.renewer.calls.Load() != 0 {
		t.Errorf("delivered %+v after %d renewals", delivered, f.renewer.calls.Load())
	}

	tokens := badgeTokens(t, jail)
	if tokens.RefreshToken != "" {
		t.Fatal("the badge carries a refresh token (I-2)")
	}
	raw, _ := os.ReadFile(filepath.Join(jail, ".credentials.json"))
	if strings.Contains(string(raw), "sk-ant-ort01-") || !strings.Contains(string(raw), `"own"`) {
		t.Errorf("credentials after delivery: refresh token present or mcpOAuth lost")
	}
	settings := readDoc(t, filepath.Join(jail, ".claude.json"))
	if _, ok := settings["projects"]; !ok {
		t.Error("the jail's project history was dropped (I-8)")
	}
	if id, _ := credential.ReadIdentity(settings[credential.IdentityKey]); id.EmailAddress != "op@example.invalid" {
		t.Errorf("identity not delivered: %+v", id)
	}
	//lint:ignore SA1019 a jail's locks are the same under ClaudeLocks and ClaudeTarget.Locks; story 003 task 1.2 kept this test unmodified on purpose.
	for _, l := range platform.ClaudeLocks(jail) {
		if _, err := os.Stat(l.Path); !os.IsNotExist(err) {
			t.Errorf("lock %s left behind", l.Path)
		}
	}
	info, _ := os.Stat(filepath.Join(jail, ".credentials.json"))
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", info.Mode().Perm())
	}
}

func TestDeliverRenewsAnAccountUnderAnHour(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 20*time.Minute), "", false); err != nil {
		t.Fatal(err)
	}
	jail := filepath.Join(f.root, "jail", "claude")
	if _, err := f.keyring.Deliver(context.Background(), "1", jail); err != nil {
		t.Fatal(err)
	}
	if f.renewer.calls.Load() != 1 {
		t.Fatalf("renewals = %d, want 1", f.renewer.calls.Load())
	}
	if got := badgeTokens(t, jail); got.ExpiresAtMillis != testNow.Add(8*time.Hour).UnixMilli() {
		t.Error("the badge was not the renewed token")
	}
}

func TestImportLeavesABadgeWhereTheLoginWas(t *testing.T) {
	f := newFixture(t)
	jail := f.login(t, "old-jail", 8*time.Hour)
	if _, _, err := f.keyring.Adopt(context.Background(), jail, "", true); err != nil {
		t.Fatal(err)
	}
	if badgeTokens(t, jail).RefreshToken != "" {
		t.Fatal("the imported directory still holds its refresh token: two copies")
	}
	state, _ := f.keyring.Store.Read()
	if len(state.Deliveries) != 1 || state.Deliveries[0].ConfigDir != jail {
		t.Errorf("deliveries = %+v", state.Deliveries)
	}
	if !strings.Contains(string(readDoc(t, filepath.Join(jail, ".credentials.json"))["mcpOAuth"]), "figma") {
		t.Error("the jail's mcpOAuth was lost")
	}
	// A badge cannot be imported back: it would store an unrenewable slot.
	if _, _, err := f.keyring.Adopt(context.Background(), jail, "", true); !errors.Is(err, credential.ErrNoRefreshToken) {
		t.Errorf("re-import err = %v", err)
	}
}

func TestRedeliverFollowsARenewalAndLeavesOwnLoginsAlone(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := filepath.Join(f.root, "a", "claude")
	b := filepath.Join(f.root, "b", "claude")
	gone := filepath.Join(f.root, "gone", "claude")
	for _, d := range []string{a, b, gone} {
		if _, err := f.keyring.Deliver(ctx, "1", d); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := f.keyring.Redeliver(ctx); n != 0 || err != nil {
		t.Fatalf("nothing was stale, yet %d rewritten (%v)", n, err)
	}

	// The account is renewed elsewhere; a still holds the replaced token.
	if _, err := f.keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Dir(gone))
	// b was logged into by hand again: it is no longer kyomei's to write.
	writeJSON(t, filepath.Join(b, ".credentials.json"), map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "x", "refreshToken": "y", "expiresAt": 1,
	}})

	n, err := f.keyring.Redeliver(ctx)
	if n != 1 {
		t.Errorf("rewrote %d, want 1 (only a)", n)
	}
	if !errors.Is(err, ErrNotDelivered) {
		t.Errorf("err = %v, want b reported as ErrNotDelivered", err)
	}
	state, _ := f.keyring.Store.Read()
	inVault, _ := credential.ReadTokens(state.Accounts[0].OAuth)
	if badgeTokens(t, a).AccessToken != inVault.AccessToken {
		t.Error("a still holds the replaced access token")
	}
	if badgeTokens(t, b).RefreshToken != "y" {
		t.Error("b's own login was overwritten")
	}
	if len(state.Deliveries) != 1 || state.Deliveries[0].ConfigDir != a {
		t.Errorf("deliveries = %+v, want only a", state.Deliveries)
	}
}

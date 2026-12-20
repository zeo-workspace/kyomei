package coordinator

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The caller's rule gets the vault and the token as they are under the locks,
// and its no is final.
func TestClearBadgeAsksAboutTheBadgeOnDisk(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "web", 8*time.Hour)
	if _, _, err := f.keyring.Adopt(context.Background(), dir, "", true); err != nil {
		t.Fatal(err)
	}
	onDisk := badgeTokens(t, dir).AccessToken

	var asked string
	answer := false
	mine := func(st *vault.State, token string) bool {
		asked = token
		if !HoldsToken(st, token) {
			t.Error("the vault does not know the badge it wrote")
		}

		return answer
	}
	if cleared, err := f.keyring.ClearBadge(context.Background(), dir, mine); cleared || err != nil {
		t.Fatalf("cleared %v, %v after a no", cleared, err)
	}
	if asked != onDisk || badgeTokens(t, dir).AccessToken != onDisk {
		t.Error("the rule saw another token, or the badge changed after a no")
	}

	answer = true
	if cleared, err := f.keyring.ClearBadge(context.Background(), dir, mine); !cleared || err != nil {
		t.Fatalf("cleared %v, %v after a yes", cleared, err)
	}
	creds := readDoc(t, filepath.Join(dir, ".credentials.json"))
	if _, err := credential.Account(creds); !errors.Is(err, credential.ErrNoAccount) {
		t.Errorf("the login is still there: %v", err)
	}
	if _, ok := creds["mcpOAuth"]; !ok {
		t.Error("the MCP logins went with it")
	}
	if cleared, err := f.keyring.ClearBadge(context.Background(), dir, mine); cleared || err != nil {
		t.Errorf("a second clear answered %v, %v; want nothing to do", cleared, err)
	}
}

func TestHoldsTokenNeverMatchesAnEmptyOne(t *testing.T) {
	if HoldsToken(&vault.State{Accounts: []vault.Account{{}}}, "") {
		t.Error("an unreadable account matched a missing token")
	}
}

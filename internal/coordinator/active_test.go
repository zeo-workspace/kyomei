package coordinator

// Story 003, task 3.2 -- ActiveAccount, the derived active account (R7.1,
// R7.2, R7.3; ROADMAP 1.5).
//
//	func (k *Keyring) ActiveAccount(ctx context.Context, target platform.ClaudeTarget) (*int, error)
//
// Hostile rows first: a token that only RESEMBLES an account's, and an
// identity that names an account while the token does not, must both answer
// nil -- the comparison is by access token and nothing else.

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestActiveAccountMatchesTheExactAccessTokenOnly(t *testing.T) {
	tokenB := token("sk-ant-oat01-", "b")

	cases := []struct {
		name  string
		setup func(t *testing.T, sf *switchFixture, a, b int)
		want  any // nil or the account number
	}{
		{
			name: "a token one character off any account's is no match",
			setup: func(t *testing.T, sf *switchFixture, _, _ int) {
				near := tokenB[:len(tokenB)-1] + "c"
				sf.writeHost(t, hostCreds(badgeOAuth(near, testNow.Add(time.Hour))), hostGlobal(identityOf("acct-b", "b@example.invalid")))
			},
			want: nil,
		},
		{
			name: "a revoked token with a matching identity and delivery is no match",
			setup: func(t *testing.T, sf *switchFixture, _, b int) {
				sf.recordDelivery(t, sf.target.ConfigDir, b)
				sf.writeHost(t, hostCreds(badgeOAuth(token("sk-ant-oat01-", "q"), testNow.Add(time.Hour))), hostGlobal(identityOf("acct-b", "b@example.invalid")))
			},
			want: nil,
		},
		{
			name: "no credentials file",
			setup: func(t *testing.T, sf *switchFixture, _, _ int) {
				_ = os.Remove(sf.credsPath())
			},
			want: nil,
		},
		{
			name: "a credentials file without claudeAiOauth",
			setup: func(t *testing.T, sf *switchFixture, _, _ int) {
				sf.writeHost(t, hostCreds(nil), hostGlobal(nil))
			},
			want: nil,
		},
		{
			name: "the second account's badge is the second account, not the first",
			setup: func(t *testing.T, sf *switchFixture, _, _ int) {
				sf.writeHost(t, hostCreds(badgeOAuth(tokenB, testNow.Add(time.Hour))), hostGlobal(identityOf("acct-a", "a@example.invalid")))
			},
			want: 2,
		},
		{
			name: "a full own login whose access token is the first account's",
			setup: func(t *testing.T, sf *switchFixture, _, _ int) {
				sf.writeHost(t, hostCreds(fullOAuth("a", testNow.Add(time.Hour))), hostGlobal(nil))
			},
			want: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sf := newSwitchFixture(t)
			a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
			b := sf.seed(t, "acct-b", "b@example.invalid", "b", 8*time.Hour)
			tc.setup(t, sf, a.Number, b.Number)

			got, err := sf.keyring.ActiveAccount(context.Background(), sf.target)
			if err != nil {
				t.Fatalf("ActiveAccount: %v", err)
			}
			if intOrNil(got) != tc.want {
				t.Errorf("ActiveAccount = %v, want %v", intOrNil(got), tc.want)
			}
			noTokenIn(t, "the event stream", sf.events.String())
		})
	}
}

// An unparseable host file is an error -- never a silent "no account" -- and
// the error carries no byte of the file (R7.3, I-9).
func TestActiveAccountReportsAnUnparseableFileWithoutItsContent(t *testing.T) {
	sf := newSwitchFixture(t)
	sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	if err := os.WriteFile(sf.credsPath(), []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-trunc`), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := sf.keyring.ActiveAccount(context.Background(), sf.target)
	if err == nil {
		t.Fatalf("an unparseable credentials file answered %v without an error", intOrNil(got))
	}
	noTokenIn(t, "the error", err.Error())
}

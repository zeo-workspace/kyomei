package main

// Story 003, validation fixes round 1 (8.2) -- R5.4 through the CLI: a refused
// renewal leaves the host untouched and exits 3 for a quarantined account, 1
// for any other refusal. Neither path reaches the network: a quarantined slot
// is refused before any call, and an expired badge-only slot has no refresh
// token to send.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

func TestSwitchCommandExitCodeWhenTheAccountCannotBeRenewed(t *testing.T) {
	expiredNoRefresh, _ := json.Marshal(map[string]any{
		"accessToken": cliToken("sk-ant-oat01-", "e"),
		"expiresAt":   time.Now().Add(-time.Hour).UnixMilli(),
	})
	cases := []struct {
		name string
		slot vault.Account
		want int
	}{
		{
			name: "a quarantined account is blocked: exit 3",
			slot: vault.Account{AccountUUID: "acct-q", Email: "q@example.invalid", OAuth: cliOAuth("q"), Quarantined: true},
			want: exitBlocked,
		},
		{
			name: "an expired account with no refresh token: exit 1",
			slot: vault.Account{AccountUUID: "acct-e", Email: "e@example.invalid", OAuth: expiredNoRefresh},
			want: exitError,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCLIHost(t, false)
			h.seedTwo(t)
			if err := h.store.Update(context.Background(), func(st *vault.State) error {
				st.Upsert(tc.slot)

				return nil
			}); err != nil {
				t.Fatal(err)
			}
			h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), cliIdentity("acct-a", "a@example.invalid"))
			snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

			code, stdout, stderr := runCLIWith(context.Background(), "switch", "3", "--json")
			if code != tc.want {
				t.Errorf("exit %d, want %d; stderr: %s", code, tc.want, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout carries %d bytes on a refusal", len(stdout))
			}
			cliRequireUnchanged(t, "after a refused renewal", snap)
		})
	}
}

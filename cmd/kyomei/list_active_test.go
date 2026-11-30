package main

// Story 003, task 4.2 -- `kyomei list --json` derives activeAccountNumber from
// the host's live access token (R7.1, R7.2; ROADMAP 1.5).
//
// Hostile rows first: tokens and identities that only RESEMBLE an account's
// answer null. An unreadable host file keeps listing working: exit 0, null,
// and a diagnostic on stderr only.

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func activeAccountNumber(t *testing.T, stdout string) any {
	t.Helper()
	var view map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("list --json stdout is not one JSON object: %v", err)
	}
	raw, ok := view["activeAccountNumber"]
	if !ok {
		t.Fatal("list --json has no activeAccountNumber key: the contract says null, never absent")
	}
	var n *int
	if err := json.Unmarshal(raw, &n); err != nil {
		t.Fatalf("activeAccountNumber is not a number or null: %s", raw)
	}
	if n == nil {
		return nil
	}

	return *n
}

func TestListActiveDerivesTheHostsAccount(t *testing.T) {
	tokenB := cliToken("sk-ant-oat01-", "b")

	cases := []struct {
		name       string
		setup      func(t *testing.T, h *cliHost)
		want       any
		wantStderr bool
	}{
		{
			name: "a token one character off account 2's is no match",
			setup: func(t *testing.T, h *cliHost) {
				h.writeHost(t, cliBadge(tokenB[:len(tokenB)-1]+"c"), cliIdentity("acct-b", "b@example.invalid"))
			},
			want: nil,
		},
		{
			name: "an identity naming account 2 with a token of no account is no match",
			setup: func(t *testing.T, h *cliHost) {
				h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "q")), cliIdentity("acct-b", "b@example.invalid"))
			},
			want: nil,
		},
		{
			name:  "no host credentials file",
			setup: func(t *testing.T, h *cliHost) {},
			want:  nil,
		},
		{
			name: "an unparseable host file keeps listing, with a diagnostic",
			setup: func(t *testing.T, h *cliHost) {
				if err := os.WriteFile(h.credsPath(), []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-trunc`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want:       nil,
			wantStderr: true,
		},
		{
			name: "account 2's badge on the host is account 2",
			setup: func(t *testing.T, h *cliHost) {
				h.writeHost(t, cliBadge(tokenB), cliIdentity("acct-a", "a@example.invalid"))
			},
			want: 2,
		},
		{
			name: "account 1's token on the host is account 1",
			setup: func(t *testing.T, h *cliHost) {
				h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "a")), nil)
			},
			want: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCLIHost(t, false)
			h.seedTwo(t)
			tc.setup(t, h)

			code, stdout, stderr := runCLIWith(context.Background(), "list", "--json")
			if code != exitActed {
				t.Fatalf("exit %d, want %d; stderr: %s", code, exitActed, stderr)
			}
			if got := activeAccountNumber(t, stdout); got != tc.want {
				t.Errorf("activeAccountNumber = %v, want %v", got, tc.want)
			}
			if tc.wantStderr && stderr == "" {
				t.Error("an unreadable host file printed no diagnostic on stderr")
			}
			if strings.Contains(stdout, "sk-ant-") || strings.Contains(stderr, "sk-ant-") {
				t.Error("list printed a token")
			}
		})
	}
}

// R7.1 under CLAUDE_CONFIG_DIR: the host is the variable's directory.
func TestListActiveFollowsCLAUDE_CONFIG_DIR(t *testing.T) {
	h := newCLIHost(t, true)
	h.seedTwo(t)
	h.writeHost(t, cliBadge(cliToken("sk-ant-oat01-", "b")), nil)

	code, stdout, stderr := runCLIWith(context.Background(), "list", "--json")
	if code != exitActed {
		t.Fatalf("exit %d; stderr: %s", code, stderr)
	}
	if got := activeAccountNumber(t, stdout); got != 2 {
		t.Errorf("activeAccountNumber = %v, want 2", got)
	}
}

package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A renewal by another process -- `kyomei renew`, the timer -- can land while
// a badges answer is being built. The member must then either hold the new
// token or be told, at its next wait, that something changed. What must never
// happen is the old badge under the new version: the member would wait on a
// version that is already current, holding a token the renewal revoked, until
// the next renewal hours later. (Found 2026-12-09 through a watch test that
// failed once in sixteen runs.)
func TestABadgeIsNeverOlderThanTheVersionItIsSentUnder(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	renewed := token("sk-ant-oat01-", "n")
	s.server.betweenSealAndVersion = func() {
		s.server.betweenSealAndVersion = nil
		if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
			var oauth map[string]any
			if err := json.Unmarshal(st.Accounts[0].OAuth, &oauth); err != nil {
				return err
			}
			oauth["accessToken"] = renewed
			raw, err := json.Marshal(oauth)
			st.Accounts[0].OAuth = raw

			return err
		}); err != nil {
			t.Error(err)
		}
	}

	resp, err := s.member.Badges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	payload, err := mesh.OpenBadge(s.member.Keys.Enc, mesh.BadgeInfo(resp.Protocol, resp.Epoch, s.member.MemberID), resp.Badges[0].Sealed)
	if err != nil {
		t.Fatal(err)
	}
	tokens, _ := credential.ReadTokens(payload.OAuth)
	holdsCurrent := bytes.Equal([]byte(tokens.AccessToken), []byte(renewed))
	wait, err := s.member.Wait(context.Background(), resp.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !holdsCurrent && !wait.Changed {
		t.Error("the member holds the token from before the renewal and its wait says nothing changed: it stays on a revoked token")
	}
}

package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

// seedMembers adds approved members, each last seen ago and taking accounts.
func (h *cliHost) seedMembers(t *testing.T, members ...vault.Member) {
	t.Helper()
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Members = append(st.Members, members...)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func seen(name string, ago time.Duration, accounts ...int) vault.Member {
	at := time.Now().Add(-ago)

	return vault.Member{ID: "id-" + name, Name: name, Accounts: accounts, RequestedAt: at, ApprovedAt: &at, LastSeenAt: &at}
}

func TestTeamListNamesTheAccountsSeveralMachinesTake(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedMembers(t, seen("ana", time.Minute, 1), seen("bia", time.Hour, 1), seen("old", 48*time.Hour, 1), seen("caio", time.Minute, 2))

	list := func() []sharedAccount {
		t.Helper()
		code, stdout, stderr := runCLIWith(context.Background(), "team", "list", "--json")
		if code != exitActed {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		var view struct {
			SharedAccounts []sharedAccount `json:"sharedAccounts"`
		}
		if err := json.Unmarshal([]byte(stdout), &view); err != nil {
			t.Fatal(err)
		}

		return view.SharedAccounts
	}
	got := list()
	if len(got) != 1 || got[0].Account != 1 || got[0].Local || !slices.Equal(got[0].Members, []string{"ana", "bia"}) {
		t.Errorf("shared = %+v, want account 1 by ana and bia", got)
	}

	// This machine is one more: a folder of its own on account 2.
	h.recordDeliveries(t, "/jail/claude")
	if err := h.store.Update(context.Background(), func(st *vault.State) error { st.RecordDelivery("/jail/claude", 2); return nil }); err != nil {
		t.Fatal(err)
	}
	if got = list(); len(got) != 2 || !got[1].Local || !slices.Equal(got[1].Members, []string{"caio"}) {
		t.Errorf("shared = %+v, want account 2 by caio and this machine too", got)
	}
	if _, _, stderr := runCLIWith(context.Background(), "team", "list"); !strings.Contains(stderr, "account 2 is taken by 2 machines: caio, this machine") {
		t.Errorf("text: %s", stderr)
	}
}

func TestLettingSomebodyOnATakenAccountWarnsAndGoesOn(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	waiting := seen("bia", 0)
	waiting.Pending, waiting.Code, waiting.LastSeenAt, waiting.ApprovedAt = true, "ABC-DEF", nil, nil
	h.seedMembers(t, seen("ana", time.Minute, 1), waiting)

	for _, args := range [][]string{
		{"team", "invite", "caio", "--accounts", "1", "--url", "https://kyomei.example.invalid"},
		{"team", "approve", "ABC-DEF", "--accounts", "1"},
		{"team", "assign", "bia", "--accounts", "1"},
	} {
		code, _, stderr := runCLIWith(context.Background(), args...)
		if code != exitActed || !strings.Contains(stderr, "account 1 is taken by 2 machines: ana, ") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	code, _, stderr := runCLIWith(context.Background(), "team", "assign", "bia", "--accounts", "2")
	if code != exitActed || strings.Contains(stderr, "is taken by") {
		t.Errorf("an account of their own warned: exit %d, %q", code, stderr)
	}
}

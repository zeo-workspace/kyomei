package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

func ofPerson(person string, m vault.Member) vault.Member {
	m.Person = person

	return m
}

func teamListJSON(t *testing.T) (members map[string]string, shared []sharedAccount) {
	t.Helper()
	code, stdout, stderr := runCLIWith(context.Background(), "team", "list", "--json")
	if code != exitActed {
		t.Fatalf("team list --json exit %d: %s", code, stderr)
	}
	var view struct {
		Members []struct {
			Name   string `json:"name"`
			Person string `json:"person"`
		} `json:"members"`
		SharedAccounts []sharedAccount `json:"sharedAccounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	members = map[string]string{}
	for _, m := range view.Members {
		members[m.Name] = m.Person
	}

	return members, view.SharedAccounts
}

func TestTeamListGroupsMachinesUnderTheirPerson(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedMembers(t, ofPerson("ana", seen("laptop", time.Minute, 1)), seen("bia", time.Minute, 2), ofPerson("ana", seen("desk", time.Hour, 1)))

	if members, _ := teamListJSON(t); members["laptop"] != "ana" || members["desk"] != "ana" || members["bia"] != "bia" {
		t.Errorf("person per member = %v", members)
	}
	_, stdout, _ := runCLIWith(context.Background(), "team", "list")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 4 || lines[0] != "ana" || !strings.HasPrefix(lines[1], "  laptop\t") || !strings.HasPrefix(lines[2], "  desk\t") || !strings.HasPrefix(lines[3], "bia\t") {
		t.Errorf("text list:\n%s", stdout)
	}
}

// Two machines of one person on one account are one person's use of it: the
// list still says both take it, and nothing warns.
func TestOnePersonOnSeveralMachinesIsNotSeveralPeople(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedMembers(t, ofPerson("ana", seen("laptop", time.Minute, 1)), ofPerson("ana", seen("desk", time.Minute, 1)), ofPerson(vault.PersonMe, seen("my-laptop", time.Minute, 2)))
	if err := h.store.Update(context.Background(), func(st *vault.State) error { st.RecordDelivery("/jail/claude", 2); return nil }); err != nil {
		t.Fatal(err)
	}

	_, shared := teamListJSON(t)
	if len(shared) != 2 || !slices.Equal(shared[0].Members, []string{"desk", "laptop"}) || !slices.Equal(shared[0].People, []string{"ana"}) {
		t.Errorf("account 1 = %+v, want two machines of ana's", shared)
	}
	if len(shared) == 2 && (!shared[1].Local || !slices.Equal(shared[1].People, []string{vault.PersonMe})) {
		t.Errorf("account 2 = %+v, want the operator's alone", shared[1])
	}
	if _, _, stderr := runCLIWith(context.Background(), "team", "list"); strings.Contains(stderr, "is taken by") {
		t.Errorf("one person per account warned: %s", stderr)
	}

	// A second person on it does.
	h.seedMembers(t, seen("bia", time.Minute, 1))
	if _, _, stderr := runCLIWith(context.Background(), "team", "list"); !strings.Contains(stderr, "account 1 is taken by 3 machines: bia, desk, laptop (2 people: ana, bia)") || strings.Contains(stderr, "account 2 is") {
		t.Errorf("two people on account 1: %s", stderr)
	}
}

func TestLettingAPersonsSecondMachineInDoesNotWarn(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	waiting := seen("desk", 0)
	waiting.Pending, waiting.Code, waiting.LastSeenAt, waiting.ApprovedAt = true, "ABC-DEF", nil, nil
	h.seedMembers(t, ofPerson("ana", seen("laptop", time.Minute, 1)), waiting)
	for _, args := range [][]string{
		{"team", "invite", "tablet", "--person", "ana", "--accounts", "1", "--url", "https://kyomei.example.invalid"},
		{"team", "approve", "ABC-DEF", "--person", "ana", "--accounts", "1"},
		{"team", "assign", "desk", "--accounts", "1"},
	} {
		if code, _, stderr := runCLIWith(context.Background(), args...); code != exitActed || strings.Contains(stderr, "is taken by") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	state, _ := h.store.Read()
	if state.Members[1].Person != "ana" || state.Invites[0].Person != "ana" {
		t.Errorf("person after approve and invite: %+v, %+v", state.Members[1], state.Invites[0])
	}
}

func TestTeamPersonNamesAndClears(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedMembers(t, seen("laptop", time.Minute))
	if code, _, stderr := runCLIWith(context.Background(), "team", "person", "laptop", "ana"); code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if members, _ := teamListJSON(t); members["laptop"] != "ana" {
		t.Errorf("after naming: %v", members)
	}
	if code, _, stderr := runCLIWith(context.Background(), "team", "person", "laptop", ""); code != exitActed {
		t.Fatalf("clearing exit %d: %s", code, stderr)
	}
	if members, _ := teamListJSON(t); members["laptop"] != "laptop" {
		t.Errorf("after clearing: %v", members)
	}
	for _, args := range [][]string{
		{"team", "person", "nobody", "ana"},
		{"team", "person", "laptop"},
		{"team", "person", "laptop", "a\x1b[2Jb"},
		{"team", "person", "laptop", strings.Repeat("a", 65)},
		{"team", "approve", "ABC-DEF", "--person", "a\nb"},
		{"team", "invite", "x", "--accounts", "1", "--person", "a\nb"},
	} {
		if code, _, _ := runCLIWith(context.Background(), args...); code != exitError {
			t.Errorf("%q: exit %d, want 1", args, code)
		}
	}
}

// SharedRenewer counts the renewals asked for and refuses one account.
type SharedRenewer struct {
	mu      sync.Mutex
	renewed []string
	refuse  string
	// left is asked at each renewal: is any of the revoked still a member?
	left func() bool
	late bool
}

func (r *SharedRenewer) Renew(_ context.Context, token string) (refresh.Grant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.late = r.late || (r.left != nil && r.left())
	r.renewed = append(r.renewed, token)
	if token == r.refuse {
		return refresh.Grant{}, errors.New("the endpoint is down")
	}

	return refresh.Grant{AccessToken: cliToken("sk-ant-oat01-", "z"), RefreshToken: cliToken("sk-ant-ort01-", "z"), ExpiresAt: time.Now().Add(8 * time.Hour)}, nil
}

func revokeWith(renewer refresh.Renewer, args ...string) (int, string) {
	var stdout, stderr strings.Builder
	code := runWith(context.Background(), append([]string{"team", "revoke"}, args...), &stdout, &stderr, deps{secrets: testSecrets, renewer: renewer})

	return code, stderr.String()
}

func TestRevokingAPersonRenewsEachAccountOnceAfterAllAreOut(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	pending := seen("tablet", 0, 2)
	pending.Pending, pending.LastSeenAt, pending.ApprovedAt = true, nil, nil
	h.seedMembers(t, ofPerson("ana", seen("laptop", time.Minute, 1, 2)), ofPerson("ana", seen("desk", time.Minute, 1)), ofPerson("ana", pending), seen("bia", time.Minute, 1))
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Invites = []vault.Invite{{ID: "i", Name: "phone", Person: "ana", Accounts: []int{1}, ExpiresAt: time.Now().Add(time.Hour)}}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	renewer := &SharedRenewer{refuse: cliToken("sk-ant-ort01-", "b"), left: func() bool {
		state, err := h.store.Read()

		return err != nil || len(state.Members) != 1
	}}
	code, stderr := revokeWith(renewer, "--person", "ana")
	if len(renewer.renewed) != 2 {
		t.Errorf("%d renewals for two accounts", len(renewer.renewed))
	}
	if renewer.late {
		t.Error("an account was renewed while a machine of the person was still a member")
	}
	if code != exitError || !strings.Contains(stderr, "until it expires for: account 2") || strings.Contains(stderr, "account 1 (") {
		t.Errorf("exit %d, and must name account 2 alone: %s", code, stderr)
	}
	for _, name := range []string{"laptop", "desk", "tablet", "phone"} {
		if !strings.Contains(stderr, name) {
			t.Errorf("the report does not name %s: %s", name, stderr)
		}
	}
	state, _ := h.store.Read()
	if len(state.Members) != 1 || state.Members[0].Name != "bia" || len(state.Invites) != 0 {
		t.Errorf("left: %+v, %+v", state.Members, state.Invites)
	}
}

func TestRevokingOneMachineLeavesThePersonsOthers(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.seedMembers(t, ofPerson("ana", seen("laptop", time.Minute, 1)), ofPerson("ana", seen("desk", time.Minute, 1)))
	if code, stderr := revokeWith(&SharedRenewer{}, "laptop"); code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if state, _ := h.store.Read(); len(state.Members) != 1 || state.Members[0].Name != "desk" {
		t.Errorf("left: %+v", state.Members)
	}
	renewer := &SharedRenewer{}
	if code, stderr := revokeWith(renewer, "--person", "ana", "--keep-badges"); code != exitActed || len(renewer.renewed) != 0 || !strings.Contains(stderr, "until it expires") {
		t.Errorf("--keep-badges: exit %d, %d renewals: %s", code, len(renewer.renewed), stderr)
	}
}

func TestRevokeTakesANameOrAPersonNeverBoth(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedMembers(t, ofPerson("ana", seen("laptop", time.Minute)))
	for _, args := range [][]string{{"laptop", "--person", "ana"}, {}, {"--person", ""}} {
		if code, stderr := revokeWith(&SharedRenewer{}, args...); code != exitError || !strings.Contains(stderr, "usage:") {
			t.Errorf("%v: exit %d, want a usage error: %.120s", args, code, stderr)
		}
	}
	if code, _ := revokeWith(&SharedRenewer{}, "--person", "nobody"); code != exitError {
		t.Errorf("an unknown person: exit %d, want 1", code)
	}
	if state, _ := h.store.Read(); len(state.Members) != 1 {
		t.Error("a refused revoke removed a member")
	}
}

package vault

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAMemberWithNoPersonIsItsOwn(t *testing.T) {
	for _, c := range []struct {
		member Member
		want   string
	}{
		{Member{Name: "ana"}, "ana"},
		{Member{Name: "laptop", Person: "ana"}, "ana"},
		{Member{Name: "desk", Person: PersonMe}, PersonMe},
	} {
		if got := c.member.PersonName(); got != c.want {
			t.Errorf("%+v is %q, want %q", c.member, got, c.want)
		}
	}
}

// The name is the member's own choice on `join --name`; being the operator is
// the operator's to say.
func TestAMemberNamedMeIsNotTheOperatorByItsNameAlone(t *testing.T) {
	m := Member{Name: PersonMe, Code: "ABC-DEF"}
	if got := m.PersonName(); got == PersonMe {
		t.Errorf("a machine that called itself %q passes for the operator", got)
	}
	m.Person = PersonMe
	if got := m.PersonName(); got != PersonMe {
		t.Errorf("the operator said it is theirs, and it is %q", got)
	}
}

func TestAnInvitesPersonBecomesTheMembers(t *testing.T) {
	st := invitingState()
	inv, err := st.AddInvite(testInviteID(), "laptop", []int{1}, proofKey32, true, transferNow, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPerson("laptop", "ana"); err != nil {
		t.Fatal(err)
	}
	m, err := st.RedeemInvite(inv.ID, accept(proofKey32), "K7Q-4XZ", nil, nil, transferNow)
	if err != nil || m.Person != "ana" || st.Members[0].Person != "ana" {
		t.Errorf("redeemed = %+v, %v; want ana's", m, err)
	}
}

func TestSetPersonNamesClearsAndRefuses(t *testing.T) {
	st := invitingState()
	st.Members = []Member{{ID: "1", Name: "laptop", Code: "AAA-AAA"}, {ID: "2", Name: "desk"}}
	if err := st.SetPerson("laptop", "ana"); err != nil || st.Members[0].Person != "ana" || st.Members[1].Person != "" {
		t.Errorf("after naming one: %+v, %v", st.Members, err)
	}
	if err := st.SetPerson("laptop", ""); err != nil || st.Members[0].Person != "" {
		t.Errorf("after clearing: %+v, %v", st.Members, err)
	}
	if err := st.SetPerson("nobody", "ana"); !errors.Is(err, ErrNoSuchMember) {
		t.Errorf("an unknown name: %v, want ErrNoSuchMember", err)
	}
}

func TestRevokingAPersonTakesEveryMachineAndInviteAndNobodyElse(t *testing.T) {
	st := invitingState()
	st.Members = []Member{
		{ID: "1", Name: "ana-laptop", Person: "ana"},
		{ID: "2", Name: "ana"}, // its own person, by name
		{ID: "3", Name: "bia"},
		{ID: "4", Name: "ana-desk", Person: "ana", Pending: true, RequestedAt: transferNow},
	}
	st.Invites = []Invite{{ID: "i", Name: "ana-tablet", Person: "ana"}, {ID: "j", Name: "caio"}}
	members, invites, err := st.RevokePerson("ana")
	if err != nil || len(members) != 3 || len(invites) != 1 || invites[0].ID != "i" {
		t.Errorf("revoked %+v and %+v, %v", members, invites, err)
	}
	left := []string{}
	for _, m := range st.Members {
		left = append(left, m.Name)
	}
	if !slices.Equal(left, []string{"bia"}) || len(st.Invites) != 1 || st.Invites[0].Name != "caio" {
		t.Errorf("left: members %v, invites %+v", left, st.Invites)
	}
	if _, _, err := st.RevokePerson("ana"); !errors.Is(err, ErrNoSuchMember) {
		t.Errorf("a second time: %v, want ErrNoSuchMember", err)
	}
}

func TestAPersonTravelsInABackup(t *testing.T) {
	st := invitingState()
	st.Members = []Member{{ID: "1", Name: "laptop", Person: "ana", Accounts: []int{1}}}
	fresh := &State{Version: stateVersion}
	if _, _, err := fresh.RestoreBackup(st.Backup(transferNow)); err != nil {
		t.Fatal(err)
	}
	if len(fresh.Members) != 1 || fresh.Members[0].Person != "ana" {
		t.Errorf("restored members = %+v", fresh.Members)
	}
}

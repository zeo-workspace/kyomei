package vault

import (
	"errors"
	"testing"
	"time"
)

func memberState(t *testing.T) *State {
	t.Helper()

	return stateWith(
		Account{AccountUUID: "a", Alias: "work", OAuth: fullOAuth("a", transferNow)},
		Account{AccountUUID: "b", OAuth: fullOAuth("b", transferNow)},
	)
}

func TestAJoinWaitsForApprovalByItsCode(t *testing.T) {
	st := memberState(t)
	m, err := st.RequestJoin("ana", "ABC-DEF", []byte("s"), []byte("e"), transferNow)
	if err != nil || !m.Pending || m.ID == "" {
		t.Fatalf("join = %+v, %v", m, err)
	}
	if _, err := st.Approve("XXX-XXX", []int{1}, transferNow); !errors.Is(err, ErrNoSuchMember) {
		t.Errorf("approving a wrong code: %v", err)
	}
	approved, err := st.Approve("ABC-DEF", []int{1, 2}, transferNow)
	if err != nil || approved.Pending || len(approved.Accounts) != 2 || approved.ApprovedAt == nil {
		t.Fatalf("approve = %+v, %v", approved, err)
	}
	if got := st.AssignedAccounts(); len(got) != 2 {
		t.Errorf("assigned = %v", got)
	}
}

func TestAPendingJoinExpires(t *testing.T) {
	st := memberState(t)
	_, _ = st.RequestJoin("ana", "ABC-DEF", nil, nil, transferNow)
	if _, err := st.Approve("ABC-DEF", []int{1}, transferNow.Add(PendingFor+time.Second)); !errors.Is(err, ErrNoSuchMember) {
		t.Errorf("approving an expired join: %v", err)
	}
	if len(st.Members) != 0 {
		t.Error("an expired join stayed in the vault")
	}
}

func TestPendingJoinsAreCapped(t *testing.T) {
	st := memberState(t)
	for i := range MaxPending {
		if _, err := st.RequestJoin(string(rune('a'+i)), "C", nil, nil, transferNow); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.RequestJoin("late", "C", nil, nil, transferNow); !errors.Is(err, ErrTooManyPending) {
		t.Errorf("err = %v, want ErrTooManyPending", err)
	}
}

func TestAnApprovedNameCannotBeTakenAgain(t *testing.T) {
	st := memberState(t)
	_, _ = st.RequestJoin("ana", "AAA-AAA", nil, nil, transferNow)
	_, _ = st.Approve("AAA-AAA", []int{1}, transferNow)
	if _, err := st.RequestJoin("ana", "BBB-BBB", nil, nil, transferNow); !errors.Is(err, ErrNameTaken) {
		t.Errorf("err = %v, want ErrNameTaken", err)
	}
}

func TestApprovalRefusesAnAccountThatDoesNotExist(t *testing.T) {
	st := memberState(t)
	_, _ = st.RequestJoin("ana", "AAA-AAA", nil, nil, transferNow)
	if _, err := st.Approve("AAA-AAA", []int{9}, transferNow); !errors.Is(err, ErrNoSuchAccount) {
		t.Errorf("err = %v, want ErrNoSuchAccount", err)
	}
}

func TestRemovingAnAccountDropsItFromMembers(t *testing.T) {
	st := memberState(t)
	_, _ = st.RequestJoin("ana", "AAA-AAA", nil, nil, transferNow)
	_, _ = st.Approve("AAA-AAA", []int{1, 2}, transferNow)
	st.Remove(1)
	if m, _ := st.ResolveMember("ana"); len(m.Accounts) != 1 || m.Accounts[0] != 2 {
		t.Errorf("member accounts after remove = %v", m.Accounts)
	}
}

func TestRevokeAndAssign(t *testing.T) {
	st := memberState(t)
	_, _ = st.RequestJoin("ana", "AAA-AAA", nil, nil, transferNow)
	if _, err := st.Assign("ana", []int{1}); err == nil {
		t.Error("assigning to a pending member succeeded")
	}
	_, _ = st.Approve("AAA-AAA", []int{1}, transferNow)
	if m, err := st.Assign("ana", []int{2}); err != nil || m.Accounts[0] != 2 {
		t.Errorf("assign = %+v, %v", m, err)
	}
	if gone, err := st.Revoke("ana"); err != nil || gone.Name != "ana" || len(st.Members) != 0 {
		t.Errorf("revoke = %+v, %v", gone, err)
	}
}

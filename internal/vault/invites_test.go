package vault

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func invitingState() *State {
	return stateWith(
		Account{AccountUUID: "a", OAuth: fullOAuth("a", transferNow)},
		Account{AccountUUID: "b", OAuth: fullOAuth("b", transferNow)},
	)
}

var proofKey32 = bytes.Repeat([]byte{9}, 32)

func accept(want []byte) func([]byte) bool {
	return func(got []byte) bool { return bytes.Equal(got, want) }
}

func TestAnInviteIsRedeemedOnceIntoAnApprovedMember(t *testing.T) {
	st := invitingState()
	inv, err := st.AddInvite(testInviteID(), "nei", []int{2}, proofKey32, false, transferNow, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.RedeemInvite(inv.ID, accept(proofKey32), "K7Q-4XZ", []byte("sign"), []byte("enc"), transferNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if m.Pending || m.Name != "nei" || len(m.Accounts) != 1 || m.Accounts[0] != 2 || m.ApprovedAt == nil {
		t.Errorf("redeemed member = %+v, want approved, named by the invite, receiving its accounts", m)
	}
	if len(st.Invites) != 0 {
		t.Error("the invite outlived its redemption")
	}
	// The same invite again: gone, whoever asks.
	if _, err := st.RedeemInvite(inv.ID, accept(proofKey32), "AAA-BBB", []byte("sign2"), []byte("enc2"), transferNow.Add(time.Hour)); !errors.Is(err, ErrInviteRefused) {
		t.Errorf("a reused invite: err = %v, want ErrInviteRefused", err)
	}
}

// Every way an invite can fail answers the same error: someone probing learns
// nothing about which invites exist.
func TestARefusedInviteSaysNothingAboutWhy(t *testing.T) {
	st := invitingState()
	inv, _ := st.AddInvite(testInviteID(), "nei", []int{1}, proofKey32, false, transferNow, time.Hour)
	for name, redeem := range map[string]func() error{
		"an unknown invite": func() error {
			_, err := st.RedeemInvite("nope", accept(proofKey32), "c", nil, nil, transferNow)
			return err
		},
		"a wrong proof": func() error {
			_, err := st.RedeemInvite(inv.ID, func([]byte) bool { return false }, "c", nil, nil, transferNow)
			return err
		},
	} {
		if err := redeem(); !errors.Is(err, ErrInviteRefused) {
			t.Errorf("%s: err = %v, want ErrInviteRefused", name, err)
		}
	}
	if len(st.Invites) != 1 {
		t.Fatal("a failed attempt consumed the invite")
	}
	if _, err := st.RedeemInvite(inv.ID, accept(proofKey32), "c", nil, nil, transferNow.Add(2*time.Hour)); !errors.Is(err, ErrInviteRefused) {
		t.Errorf("an expired invite: err = %v, want ErrInviteRefused", err)
	}
}

func TestAnInviteWithConfirmLeavesTheMemberPending(t *testing.T) {
	st := invitingState()
	inv, _ := st.AddInvite(testInviteID(), "nei", []int{1, 2}, proofKey32, true, transferNow, time.Hour)
	m, err := st.RedeemInvite(inv.ID, accept(proofKey32), "K7Q-4XZ", []byte("s"), []byte("e"), transferNow)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Pending || len(m.Accounts) != 2 {
		t.Fatalf("member = %+v, want pending and remembering the invite's accounts", m)
	}
	// The operator approves by code; the accounts are the invite's unless
	// they say otherwise.
	approved, err := st.Approve("K7Q-4XZ", nil, transferNow)
	if err != nil || approved.Pending || len(approved.Accounts) != 2 {
		t.Errorf("approve without accounts = %+v, %v; want the invite's two", approved, err)
	}
}

func TestInvitesAreRefusedForTakenNamesAndUnknownAccounts(t *testing.T) {
	st := invitingState()
	if _, err := st.AddInvite(testInviteID(), "nei", []int{7}, proofKey32, false, transferNow, time.Hour); err == nil {
		t.Error("an invite to an account that does not exist was recorded")
	}
	if _, err := st.AddInvite(testInviteID(), "nei", nil, proofKey32, false, transferNow, time.Hour); err == nil {
		t.Error("an invite to no account was recorded")
	}
	if _, err := st.AddInvite(testInviteID(), "nei", []int{1}, []byte("short"), false, transferNow, time.Hour); err == nil {
		t.Error("an invite with a short proof key was recorded")
	}
	if _, err := st.AddInvite(testInviteID(), "nei", []int{1}, proofKey32, false, transferNow, time.Hour); err != nil {
		t.Fatal(err)
	}
	// A second invite for the same name replaces the first: the operator
	// lost the line, or sent it to the wrong chat.
	second, err := st.AddInvite(testInviteID(), "nei", []int{2}, proofKey32, false, transferNow, time.Hour)
	if err != nil || len(st.Invites) != 1 || st.Invites[0].ID != second.ID {
		t.Errorf("a second invite for the same name: %v, %d invite(s)", err, len(st.Invites))
	}
	st.Members = append(st.Members, Member{ID: "m", Name: "ana"})
	if _, err := st.AddInvite(testInviteID(), "ana", []int{1}, proofKey32, false, transferNow, time.Hour); !errors.Is(err, ErrNameTaken) {
		t.Errorf("an invite under an approved member's name: err = %v, want ErrNameTaken", err)
	}
}

func TestTheCoordinatorKeyIsMadeOnceAndTravelsInABackup(t *testing.T) {
	st := invitingState()
	first, err := st.EnsureCoordinatorKey()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := st.EnsureCoordinatorKey()
	if !first.Equal(second) {
		t.Fatal("the coordinator key changed between two reads: every invited member's pin would break")
	}
	// A restored coordinator must be the one its members pinned.
	fresh := &State{Version: stateVersion}
	if _, _, err := fresh.RestoreBackup(st.Backup(transferNow)); err != nil {
		t.Fatal(err)
	}
	restored, _ := fresh.EnsureCoordinatorKey()
	if !restored.Equal(first) {
		t.Error("a restored vault has another coordinator key")
	}
	// A vault that already has one keeps it.
	other := invitingState()
	own, _ := other.EnsureCoordinatorKey()
	_, _, _ = other.RestoreBackup(st.Backup(transferNow))
	if kept, _ := other.EnsureCoordinatorKey(); !kept.Equal(own) {
		t.Error("a restore replaced a coordinator key that was already there")
	}
}

func testInviteID() string {
	id, _ := NewInviteID()

	return id
}

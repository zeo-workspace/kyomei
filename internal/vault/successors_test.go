package vault

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/lucascouts/kyomei/internal/credential"
)

// sharing is a coordinator with two renewable accounts, a long-lived one, and
// the member laptop, who receives all of them.
func sharing(t *testing.T) *State {
	t.Helper()
	badge, _ := credential.Badge(fullOAuth("c", transferNow))
	st := stateWith(
		Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: fullOAuth("a", transferNow), Copy: CopyState{Version: 7}},
		Account{AccountUUID: "b", Email: "b@example.invalid", OAuth: fullOAuth("b", transferNow)},
		Account{AccountUUID: "c", Email: "c@example.invalid", OAuth: badge, LongLived: true},
	)
	st.Members = []Member{{ID: "m-laptop", Name: "laptop", Accounts: []int{1, 2, 3}}, {ID: "m-ana", Name: "ana", Accounts: []int{1}}}

	return st
}

// The first copy of an account that is this vault's alone starts from the login
// here. One whose earlier copies were not ended yet keeps its version: named
// fresh, it would outrank a login that a former successor renewed. A second
// successor changes nothing.
func TestNamingASuccessorMakesFreshOnlyWhatIsThisVaultsAlone(t *testing.T) {
	st := sharing(t)
	m, dropped, err := st.SetSuccessor("laptop", []int{2, 1, 2})
	if err != nil || len(dropped) != 0 || !slices.Equal(m.Successor, []int{1, 2}) {
		t.Fatalf("SetSuccessor = %+v, dropped %v, %v", m, dropped, err)
	}
	if !st.Accounts[1].Copy.Fresh || !st.HasSuccessors() || !st.Shared(1) || st.Shared(3) {
		t.Errorf("account 2 = %+v, shared(1) %v, shared(3) %v", st.Accounts[1].Copy, st.Shared(1), st.Shared(3))
	}
	if st.Accounts[0].Copy != (CopyState{Version: 7}) {
		t.Errorf("account 1, with a copy still open, became %+v; want version 7", st.Accounts[0].Copy)
	}
	st.Accounts[0].Copy = CopyState{Version: 8}
	if _, _, err := st.SetSuccessor("ana", []int{1}); err != nil {
		t.Fatal(err)
	}
	if st.Accounts[0].Copy != (CopyState{Version: 8}) {
		t.Errorf("a second successor reset the account's version: %+v", st.Accounts[0].Copy)
	}
	if _, dropped, err = st.SetSuccessor("laptop", []int{2}); err != nil || !slices.Equal(dropped, []int{1}) {
		t.Errorf("dropped %v, %v, want account 1", dropped, err)
	}
}

func TestOnlyALoginThatRenewsCanBeCopied(t *testing.T) {
	cases := map[string]struct {
		change func(*State)
		number int
		want   error
	}{
		"long-lived":    {func(*State) {}, 3, ErrCannotCopy},
		"no account id": {func(st *State) { st.Accounts[0].AccountUUID = "" }, 1, ErrCannotCopy},
		"moved away":    {func(st *State) { st.MarkExported(1, transferNow) }, 1, ErrExported},
		"not assigned":  {func(st *State) { st.Members[0].Accounts = []int{2} }, 1, nil},
		"still pending": {func(st *State) { st.Members[0].Pending = true }, 1, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			st := sharing(t)
			tc.change(st)
			_, _, err := st.SetSuccessor("laptop", []int{tc.number})
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if st.HasSuccessors() {
				t.Error("the member was made a successor all the same")
			}
		})
	}
}

// A successor would go on renewing an account that was removed or moved away.
func TestASharedAccountCannotLeaveTheVault(t *testing.T) {
	st := sharing(t)
	if _, _, err := st.SetSuccessor("laptop", []int{1}); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckNotShared(1); !errors.Is(err, ErrHoldsCopy) {
		t.Errorf("shared account: %v, want ErrHoldsCopy", err)
	}
	if err := st.CheckNotShared(2); err != nil {
		t.Errorf("an account nobody else holds: %v", err)
	}
}

// Neither does a login that may be spent: whoever got it could not renew it.
func TestALoginThatMayBeSpentCannotLeaveTheVault(t *testing.T) {
	st := sharing(t)
	for _, tc := range []struct {
		arbiter string
		copy    CopyState
		leaves  bool
	}{
		{"", CopyState{}, true},
		{"", CopyState{Version: 7, Behind: 8}, false},
		{"https://arbiter.example.invalid", CopyState{Version: 7, Ended: true}, true},
		{"https://arbiter.example.invalid", CopyState{Restored: true}, false},
		{"", CopyState{Restored: true}, true}, // nobody ever had a copy
	} {
		st.Arbiter, st.Accounts[1].Copy = tc.arbiter, tc.copy
		if err := st.CheckMayLeave(2); (err == nil) != tc.leaves || (err != nil && !errors.Is(err, ErrMayBeSpent)) {
			t.Errorf("arbiter %q, %+v: %v; want it to leave: %t", tc.arbiter, tc.copy, err, tc.leaves)
		}
	}
	st.Members[0].Successor = []int{1}
	if err := st.CheckMayLeave(1); !errors.Is(err, ErrHoldsCopy) {
		t.Errorf("a shared account: %v, want ErrHoldsCopy", err)
	}
}

// A backup whose versions another arbiter counted: none of them is compared.
func TestABackupOfAnotherArbitersVersionsStartsFromNone(t *testing.T) {
	st := sharing(t)
	st.Arbiter, st.ArbiterID = "https://arbiter.example.invalid", "one"
	backup := st.Backup(transferNow)
	for now, want := range map[string]uint64{"": 7, "one": 7, "two": 0} {
		here := &State{ArbiterID: now, Epoch: 3}
		if now != "" {
			here.Arbiter = "https://arbiter.example.invalid"
		}
		if _, _, err := here.RestoreBackup(backup); err != nil {
			t.Fatal(err)
		}
		if got := here.Accounts[0].Copy; got != (CopyState{Version: want, Restored: true}) {
			t.Errorf("restored where the arbiter is %q: %+v, want version %d", now, got, want)
		}
	}
}

func TestACopyIsBehindOnlyALaterRenewal(t *testing.T) {
	cases := []struct {
		copy CopyState
		want bool
	}{
		{CopyState{Version: 3}, false},
		{CopyState{Version: 3, Behind: 3}, false},
		{CopyState{Version: 3, Behind: 4}, true},
		// Logged in to again: a login of its own, which no renewal elsewhere spends.
		{CopyState{Version: 3, Behind: 4, Fresh: true}, false},
	}
	for _, tc := range cases {
		if got := tc.copy.IsBehind(); got != tc.want {
			t.Errorf("%+v.IsBehind() = %v", tc.copy, got)
		}
	}
}

// The arbiter sees this name, so it must not be the account's id.
func TestTheNameTheArbiterSeesDoesNotNameTheAccount(t *testing.T) {
	a, b := Account{AccountUUID: "uuid-a"}, Account{AccountUUID: "uuid-b"}
	if a.CopyID() == b.CopyID() || a.CopyID() != (Account{AccountUUID: "uuid-a", Email: "other"}).CopyID() {
		t.Error("the name does not follow the account")
	}
	if len(a.CopyID()) != 16 || a.CopyID() == a.AccountUUID || (Account{}).CopyID() != "" {
		t.Errorf("CopyID = %q", a.CopyID())
	}
}

// A backup is older than the renewals made since: the version it carries is
// how a restored coordinator finds out, and the login in it is not a new one.
func TestARestoredCoordinatorKeepsItsSuccessorsAndVersions(t *testing.T) {
	st := sharing(t)
	st.Arbiter = "https://arbiter.example.invalid"
	if _, _, err := st.SetSuccessor("laptop", []int{1, 2}); err != nil {
		t.Fatal(err)
	}
	st.Accounts[0].Copy = CopyState{Version: 9}
	key, err := st.EnsureCopyKey()
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := st.EnsureCopyKey(); !bytes.Equal(again.Bytes(), key.Bytes()) {
		t.Error("the key copies are sealed to changed between two reads")
	}

	restored := &State{}
	if _, _, err := restored.RestoreBackup(st.Backup(transferNow)); err != nil {
		t.Fatal(err)
	}
	laptop, err := restored.ResolveMember("laptop")
	if err != nil || !slices.Equal(laptop.Successor, []int{1, 2}) || restored.Arbiter != st.Arbiter {
		t.Fatalf("restored member %+v, arbiter %q, %v", laptop, restored.Arbiter, err)
	}
	if got := restored.Accounts[0].Copy; got != (CopyState{Version: 9, Restored: true}) {
		t.Errorf("restored copy = %+v, want version 9, to be checked with the arbiter", got)
	}
}

// The logins become this vault's alone only by the operator's word that the
// arbiter is gone, and not while anybody is still named.
func TestLeavingTheArbiterClosesWhatIsNotBehind(t *testing.T) {
	st := sharing(t)
	st.Arbiter = "https://arbiter.example.invalid"
	st.Accounts[1].Copy = CopyState{Version: 3, Behind: 5}
	if _, _, err := st.SetSuccessor("laptop", []int{1, 2}); err != nil {
		t.Fatal(err)
	}
	if st.LeaveArbiter(); st.Arbiter == "" || st.Accounts[0].Copy.Version != 7 {
		t.Fatal("the arbiter was left while a successor is named")
	}
	if _, _, err := st.SetSuccessor("laptop", nil); err != nil {
		t.Fatal(err)
	}
	if got := st.OpenCopies(); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("open copies = %v, want both: nobody named is not nobody holding", got)
	}
	st.LeaveArbiter()
	if st.Arbiter != "" || st.Accounts[0].Copy != (CopyState{}) || !st.Accounts[1].Copy.IsBehind() {
		t.Errorf("arbiter %q, copies %+v and %+v; want the second still unusable", st.Arbiter, st.Accounts[0].Copy, st.Accounts[1].Copy)
	}
}

// A login that is this vault's alone keeps the version it was ended at, for the
// backups, and starts over when somebody is named again.
func TestAnEndedCopyIsThisVaultsAlone(t *testing.T) {
	st := sharing(t)
	st.Arbiter = "https://arbiter.example.invalid"
	st.Accounts[0].Copy = CopyState{Version: 7, Ended: true}
	if len(st.OpenCopies()) != 0 {
		t.Error("an ended copy counts as open")
	}
	if stored, _ := st.Upsert(st.Accounts[0]); stored.Copy != (CopyState{Version: 7, Ended: true}) {
		t.Errorf("a new login on it: %+v", stored.Copy)
	}
	if got := st.Backup(transferNow).Accounts[0].CopyVersion; got != 7 {
		t.Errorf("the backup says version %d, want 7", got)
	}
	if _, _, err := st.SetSuccessor("laptop", []int{1}); err != nil {
		t.Fatal(err)
	}
	if st.Accounts[0].Copy != (CopyState{Version: 7, Fresh: true}) {
		t.Errorf("named again: %+v, want a login to announce, with its version kept for the backups", st.Accounts[0].Copy)
	}
}

// A login made while a former successor may still have a copy is announced too.
func TestANewLoginIsFreshWhileACopyIsOpen(t *testing.T) {
	st := sharing(t)
	st.Arbiter = "https://arbiter.example.invalid"
	for number, want := range map[int]bool{1: true, 2: false} {
		in := st.Accounts[number-1]
		in.Copy = CopyState{}
		if stored, _ := st.Upsert(in); stored.Copy.Fresh != want {
			t.Errorf("account %d logged in again: %+v, want fresh %t", number, stored.Copy, want)
		}
	}
}

package vault

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

var transferNow = time.Unix(1_900_000_000, 0)

func stateWith(accounts ...Account) *State {
	st := &State{Version: stateVersion}
	for _, a := range accounts {
		st.Upsert(a)
	}

	return st
}

func TestAnAccessOnlyExportCarriesNoRefreshToken(t *testing.T) {
	acct := Account{Number: 1, Email: "a@example.invalid", OAuth: fullOAuth("r", transferNow)}
	out, err := ExportAccount(acct, ExportAccessOnly)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out.OAuth, []byte("refreshToken")) || bytes.Contains(out.OAuth, []byte("sk-ant-ort01-")) {
		t.Errorf("access-only export kept the refresh token: %s", out.OAuth)
	}
}

func TestAnExportedAccountCannotBeExportedAgain(t *testing.T) {
	at := transferNow
	acct := Account{Number: 1, OAuth: fullOAuth("r", transferNow), ExportedAt: &at}
	for _, kind := range []ExportKind{ExportFull, ExportAccessOnly} {
		if _, err := ExportAccount(acct, kind); !errors.Is(err, ErrExported) {
			t.Errorf("%s: err = %v, want ErrExported", kind, err)
		}
	}
}

func TestAFullExportNeedsARefreshToken(t *testing.T) {
	badge, _ := credential.Badge(fullOAuth("r", transferNow))
	if _, err := ExportAccount(Account{Number: 1, OAuth: badge}, ExportFull); !errors.Is(err, credential.ErrNoRefreshToken) {
		t.Fatalf("err = %v, want ErrNoRefreshToken", err)
	}
}

func TestMarkExportedDropsOnlyThatAccountsDeliveries(t *testing.T) {
	st := stateWith(
		Account{AccountUUID: "a", OAuth: fullOAuth("a", transferNow)},
		Account{AccountUUID: "b", OAuth: fullOAuth("b", transferNow)},
	)
	st.RecordDelivery("/jail/one", 1)
	st.RecordDelivery("/jail/two", 2)
	st.RecordDelivery("/jail/three", 1)

	dropped := st.MarkExported(1, transferNow)
	if len(dropped) != 2 || len(st.Deliveries) != 1 || st.Deliveries[0].Account != 2 {
		t.Errorf("dropped %v, kept %+v", dropped, st.Deliveries)
	}
	if st.Accounts[0].ExportedAt == nil || st.Accounts[1].ExportedAt != nil {
		t.Error("the exported mark landed on the wrong slot")
	}
}

func TestRestoreIntoAnEmptyVaultAddsTheAccount(t *testing.T) {
	st := stateWith()
	r, err := st.Restore(ExportedAccount{Alias: "work", Email: "a@example.invalid", AccountUUID: "a", OAuth: fullOAuth("r", transferNow)}, ExportFull)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != Added || r.Number != 1 || st.Accounts[0].Alias != "work" || !st.Accounts[0].HasRefreshToken() {
		t.Errorf("restore = %+v, slot %+v", r, st.Accounts[0])
	}
}

func TestRestoreDropsAnAliasAnotherSlotAnswersTo(t *testing.T) {
	st := stateWith(Account{AccountUUID: "x", Alias: "work", OAuth: fullOAuth("x", transferNow)})
	r, err := st.Restore(ExportedAccount{Alias: "work", AccountUUID: "a", OAuth: fullOAuth("r", transferNow)}, ExportFull)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != Added || st.Accounts[1].Alias != "" {
		t.Errorf("restore = %+v, alias %q", r, st.Accounts[1].Alias)
	}
}

// The safety rule: a slot that can renew is never downgraded to a badge.
func TestAnAccessOnlyRestoreNeverDowngradesARenewableSlot(t *testing.T) {
	st := stateWith(Account{AccountUUID: "a", OAuth: fullOAuth("old", transferNow)})
	badge, _ := credential.Badge(fullOAuth("new", transferNow.Add(time.Hour)))
	r, err := st.Restore(ExportedAccount{AccountUUID: "a", OAuth: badge}, ExportAccessOnly)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != Kept || !st.Accounts[0].HasRefreshToken() {
		t.Errorf("restore = %+v; the slot lost its refresh token", r)
	}
}

func TestTheLaterExpiryWins(t *testing.T) {
	st := stateWith(Account{AccountUUID: "a", OAuth: fullOAuth("cur", transferNow)})

	older, _ := st.Restore(ExportedAccount{AccountUUID: "a", OAuth: fullOAuth("old", transferNow.Add(-time.Hour))}, ExportFull)
	if older.Outcome != Kept {
		t.Errorf("an older token replaced a newer one: %+v", older)
	}
	newer, _ := st.Restore(ExportedAccount{AccountUUID: "a", OAuth: fullOAuth("new", transferNow.Add(time.Hour))}, ExportFull)
	if newer.Outcome != Replaced || !bytes.Contains(st.Accounts[0].OAuth, []byte("sk-ant-ort01-newnew")) {
		t.Errorf("a newer token did not replace the slot: %+v", newer)
	}
}

// The round trip: exported from here, renewed there, exported back.
func TestRestoringAnExportedSlotBringsItBack(t *testing.T) {
	st := stateWith(Account{AccountUUID: "a", OAuth: fullOAuth("cur", transferNow)})
	st.MarkExported(1, transferNow)
	r, err := st.Restore(ExportedAccount{AccountUUID: "a", OAuth: fullOAuth("back", transferNow)}, ExportFull)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != Replaced || st.Accounts[0].ExportedAt != nil {
		t.Errorf("restore = %+v, exportedAt %v", r, st.Accounts[0].ExportedAt)
	}
}

func TestAnAccessOnlyBundleWithARefreshTokenIsRefused(t *testing.T) {
	st := stateWith()
	if _, err := st.Restore(ExportedAccount{AccountUUID: "a", OAuth: fullOAuth("r", transferNow)}, ExportAccessOnly); err == nil {
		t.Fatal("an access-only bundle carrying a refresh token was accepted")
	}
}

func TestReactivateClearsTheMark(t *testing.T) {
	st := stateWith(Account{AccountUUID: "a", OAuth: fullOAuth("r", transferNow)})
	if _, err := st.Reactivate("1"); err == nil {
		t.Error("reactivating an account that was never exported succeeded")
	}
	st.MarkExported(1, transferNow)
	if n, err := st.Reactivate("1"); err != nil || n != 1 || st.Accounts[0].ExportedAt != nil {
		t.Errorf("reactivate = %d, %v", n, err)
	}
}

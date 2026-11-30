package coordinator

// Story 003, task 2.1 -- tech review M1: a full credential whose global config
// carries no accountUuid must not be adopted again on every call.

import (
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

func TestArchiveOutgoingWithoutAnAccountUUIDAdoptsOnce(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	st := &vault.State{Version: 1, Accounts: []vault.Account{a}}
	live := archiveDoc(t, hostCreds(fullOAuth("x", testNow.Add(3*time.Hour))))
	global := archiveDoc(t, hostGlobal(nil))

	first, err := archiveOutgoing(st, archiveTarget, live, global, a)
	if err != nil {
		t.Fatal(err)
	}
	if first.Adopted == nil || len(st.Accounts) != 2 {
		t.Fatalf("first call: Adopted %v, %d slots; want the login adopted into a second slot", intOrNil(first.Adopted), len(st.Accounts))
	}

	again, err := archiveOutgoing(st, archiveTarget, live, global, a)
	if err != nil {
		t.Fatal(err)
	}
	if again.Adopted != nil || again.VaultChanged || len(st.Accounts) != 2 {
		t.Errorf("second call: Adopted %v, VaultChanged %v, %d slots; want the stored login recognised by its refresh token",
			intOrNil(again.Adopted), again.VaultChanged, len(st.Accounts))
	}
}

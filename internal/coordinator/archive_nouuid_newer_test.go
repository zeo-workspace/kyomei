package coordinator

// Story 003, validation fixes round 1 (8.1) -- R3.2 without an accountUuid,
// the live copy being the newer one: the matched slot is updated in place, it
// never gains a twin (audit finding, 2026-11-30).

import (
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

func TestArchiveOutgoingWithoutAnAccountUUIDUpdatesTheMatchedSlotWhenTheLiveCopyIsNewer(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	// Slot 2 holds the login as adopted earlier, without an identity, and
	// expiring sooner than the live copy that carries the same refresh token.
	stale := vault.Account{Number: 2, OAuth: fullOAuth("x", testNow.Add(1*time.Hour))}
	st := &vault.State{Version: 1, Accounts: []vault.Account{a, stale}}
	newer := fullOAuth("x", testNow.Add(6*time.Hour))
	live := archiveDoc(t, hostCreds(newer))
	global := archiveDoc(t, hostGlobal(nil))

	res, err := archiveOutgoing(st, archiveTarget, live, global, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Accounts) != 2 {
		t.Fatalf("%d slots, want 2: the newer live login became a twin of slot 2", len(st.Accounts))
	}
	if res.Adopted != nil || !res.VaultChanged {
		t.Errorf("result = {Adopted %v, VaultChanged %v}, want slot 2 updated, nothing adopted", intOrNil(res.Adopted), res.VaultChanged)
	}
	if got := st.Accounts[1]; got.Number != 2 || !sameJSON(t, got.OAuth, newer) {
		t.Error("slot 2 does not hold the newer live login")
	}
}

package coordinator

// A slot handed out by `restore --host` (or a full export) and met again as
// the host's full login: the same login, or a renewed one, comes back and the
// slot renews again; an older one is still refused (hub docs/SPIKE-6.79-6.82.md).

import (
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

func exportedSlot(expiresIn time.Duration) *vault.State {
	slot := archiveAccount(3, "acct-x", "x@example.invalid", "x", expiresIn)
	at := testNow
	slot.ExportedAt = &at

	return &vault.State{Version: 1, Accounts: []vault.Account{slot}}
}

func TestArchiveOutgoingTakesBackTheLoginItHandedOut(t *testing.T) {
	for _, tc := range []struct {
		name     string
		liveLife time.Duration
	}{{"the same login", 8 * time.Hour}, {"renewed by the host", 9 * time.Hour}} {
		t.Run(tc.name, func(t *testing.T) {
			st := exportedSlot(8 * time.Hour)
			live := archiveDoc(t, hostCreds(fullOAuth("x", testNow.Add(tc.liveLife))))
			global := archiveDoc(t, hostGlobal(identityOf("acct-x", "x@example.invalid")))

			res, err := archiveOutgoing(st, archiveTarget, live, global, st.Accounts[0])
			if err != nil {
				t.Fatal(err)
			}
			if !res.VaultChanged || res.Adopted != nil {
				t.Errorf("result = %+v, want the slot updated in place", res)
			}
			if st.Accounts[0].ExportedAt != nil {
				t.Error("the slot is still marked exported; it would never renew again")
			}
		})
	}
}

func TestArchiveOutgoingKeepsAnExportedSlotFromAnOlderLogin(t *testing.T) {
	st := exportedSlot(8 * time.Hour)
	before := stateBytes(t, st)
	live := archiveDoc(t, hostCreds(fullOAuth("x", testNow.Add(2*time.Hour))))
	global := archiveDoc(t, hostGlobal(identityOf("acct-x", "x@example.invalid")))

	res, err := archiveOutgoing(st, archiveTarget, live, global, st.Accounts[0])
	if err != nil {
		t.Fatal(err)
	}
	if res.VaultChanged || stateBytes(t, st) != before {
		t.Error("an older login replaced the handed-out slot")
	}
}

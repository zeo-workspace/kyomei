package vault

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

// backedUp is a coordinator's vault worth backing up: slots 1, 2 and 4 (3 was
// removed, so numbers have a gap), one of them a long-lived token with no
// refresh token, one member receiving 2 and 4, and an epoch members have seen.
func backedUp(t *testing.T) *State {
	t.Helper()
	badge, _ := credential.Badge(fullOAuth("s", transferNow))
	st := stateWith(
		Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: fullOAuth("a", transferNow)},
		Account{AccountUUID: "b", Email: "b@example.invalid", OAuth: fullOAuth("b", transferNow)},
		Account{AccountUUID: "gone", OAuth: fullOAuth("g", transferNow)},
		Account{AccountUUID: "s", Email: "s@example.invalid", OAuth: badge, LongLived: true},
	)
	st.Remove(3)
	st.RecordDelivery("/jail/one", 1)
	st.Epoch = 12
	seen := transferNow
	st.Members = []Member{
		{ID: "m-nei", Name: "nei", Code: "AAA-BBB", SignPub: []byte("sign"), EncPub: []byte("enc"), Accounts: []int{2, 4}, LastSeenAt: &seen},
		{ID: "m-wait", Name: "waiting", Code: "CCC-DDD", Pending: true},
	}

	return st
}

// A backup copies; it must not do what a full export does to the source.
func TestABackupLeavesTheVaultAsItWas(t *testing.T) {
	st := backedUp(t)
	bundle := st.Backup(transferNow)
	if bundle.Kind != ExportBackup || len(bundle.Accounts) != 3 {
		t.Fatalf("backup = kind %q with %d accounts, want backup with 3", bundle.Kind, len(bundle.Accounts))
	}
	for _, a := range st.Accounts {
		if a.ExportedAt != nil {
			t.Errorf("account %d was marked exported by a backup", a.Number)
		}
	}
	if len(st.Deliveries) != 1 {
		t.Error("a backup dropped a delivery")
	}
	if bundle.Team == nil || bundle.Team.Epoch != 12 || len(bundle.Team.Members) != 1 || bundle.Team.Members[0].Name != "nei" {
		t.Errorf("team in the backup = %+v, want epoch 12 and the one approved member", bundle.Team)
	}
}

// An account whose refresh token left with a full export is dead here: a
// backup of it would restore a token that logs someone else out.
func TestABackupSkipsAccountsThatWereMovedAway(t *testing.T) {
	st := backedUp(t)
	st.MarkExported(1, transferNow)
	bundle := st.Backup(transferNow)
	for _, a := range bundle.Accounts {
		if a.AccountUUID == "a" {
			t.Error("the backup carries an account that was exported away")
		}
	}
}

func TestABackupRoundTripsThroughItsFileIntoAnEmptyVault(t *testing.T) {
	source := backedUp(t)
	file, err := SealBundle([]byte("correct horse battery staple"), source.Backup(transferNow))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file, []byte("sk-ant-")) || bytes.Contains(file, []byte("example.invalid")) || bytes.Contains(file, []byte("nei")) {
		t.Fatal("the backup file holds a token, an e-mail or a member's name in clear")
	}
	bundle, err := OpenBundle([]byte("correct horse battery staple"), file)
	if err != nil {
		t.Fatal(err)
	}

	// The drill compares a downloaded backup with the vault by fingerprint:
	// the trip through the file must not change it.
	if BundleFingerprint(bundle) != BundleFingerprint(source.Backup(transferNow.Add(time.Hour))) {
		t.Error("a backup read back from its file no longer has the vault's fingerprint")
	}

	fresh := &State{Version: stateVersion}
	accounts, team, err := fresh.RestoreBackup(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 3 || team.MembersAdded != 1 {
		t.Fatalf("restored %d accounts and %d members, want 3 and 1", len(accounts), team.MembersAdded)
	}
	// The fencing memory: members refuse an epoch below the one they saw, so
	// a restored coordinator must start from it.
	if fresh.Epoch != 12 {
		t.Errorf("epoch after restore = %d, want 12", fresh.Epoch)
	}
	// The source had slots 1, 2, 4; the fresh vault numbers them 1, 2, 3. The
	// member received b and the long-lived token, and must still receive
	// exactly those -- by identity, not by the old numbers.
	nei := fresh.FindMember("m-nei")
	if nei == nil || nei.Pending || nei.LastSeenAt != nil {
		t.Fatalf("restored member = %+v", nei)
	}
	var got []string
	for _, n := range nei.Accounts {
		a, err := fresh.Resolve(strconv.Itoa(n))
		if err != nil {
			t.Fatalf("the member is assigned slot %d, which does not exist", n)
		}
		got = append(got, a.AccountUUID)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"b", "s"}) {
		t.Errorf("the restored member receives %v, want [b s]", got)
	}
	for _, a := range fresh.Accounts {
		if a.AccountUUID == "s" && (!a.LongLived || a.HasRefreshToken()) {
			t.Errorf("the long-lived token came back as %+v", a)
		}
		if a.AccountUUID == "b" && !a.HasRefreshToken() {
			t.Error("a renewable account came back unable to renew")
		}
	}
}

// Restoring over a live vault never takes a member away, never replaces one,
// and never lowers the epoch.
func TestRestoringABackupOverALiveVaultOnlyAdds(t *testing.T) {
	bundle := backedUp(t).Backup(transferNow)
	live := backedUp(t)
	live.Epoch = 30
	live.Members[0].Accounts = []int{1}
	_, team, err := live.RestoreBackup(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if live.Epoch != 30 {
		t.Errorf("epoch lowered to %d", live.Epoch)
	}
	if team.MembersAdded != 0 || !slices.Equal(live.FindMember("m-nei").Accounts, []int{1}) {
		t.Errorf("a member already here was changed: added=%d accounts=%v", team.MembersAdded, live.FindMember("m-nei").Accounts)
	}
}

func TestTheFingerprintMovesWithWhatABackupHolds(t *testing.T) {
	st := backedUp(t)
	base := BundleFingerprint(st.Backup(transferNow))
	if base != BundleFingerprint(st.Backup(transferNow.Add(time.Hour))) {
		t.Error("the fingerprint changed with the clock alone")
	}
	seen := transferNow.Add(time.Hour)
	st.Members[0].LastSeenAt = &seen
	if base != BundleFingerprint(st.Backup(transferNow)) {
		t.Error("the fingerprint changed because a member fetched a badge")
	}
	st.Accounts[0].OAuth = fullOAuth("renewed", transferNow)
	renewed := BundleFingerprint(st.Backup(transferNow))
	if renewed == base {
		t.Error("the fingerprint did not change after a renewal")
	}
	st.Members[0].Accounts = []int{2}
	if BundleFingerprint(st.Backup(transferNow)) == renewed {
		t.Error("the fingerprint did not change after an assignment")
	}
}

// kyomei 0.7.0 does not know the kind, and must refuse the file rather than
// restore the accounts and silently drop the team.
func TestAFullExportStillRefusesAnUnknownKind(t *testing.T) {
	file, _ := SealBundle([]byte("correct horse battery staple"), Bundle{Kind: "something-newer"})
	if _, err := OpenBundle([]byte("correct horse battery staple"), file); err == nil || errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("err = %v, want the unknown-kind refusal", err)
	}
}

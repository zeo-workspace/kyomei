package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

func tempStore(t *testing.T) (*Store, platform.Paths) {
	t.Helper()
	root := t.TempDir()
	paths := platform.Paths{
		VaultFile: filepath.Join(root, "data", "vault.json"),
		KeyFile:   filepath.Join(root, "config", "vault.key"),
	}

	return New(paths), paths
}

func TestARoundTripIsEncryptedAtRest(t *testing.T) {
	store, paths := tempStore(t)
	marker := "marker-" + "that-must-not-appear-in-clear"
	err := store.Update(context.Background(), func(st *State) error {
		st.Upsert(Account{Email: "a@example.invalid", OAuth: json.RawMessage(`{"accessToken":"` + marker + `"}`)})

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	onDisk, _ := os.ReadFile(paths.VaultFile)
	if bytes.Contains(onDisk, []byte(marker)) || bytes.Contains(onDisk, []byte("example.invalid")) {
		t.Fatal("the vault file holds account data in clear")
	}
	for _, p := range []string{paths.VaultFile, paths.KeyFile} {
		if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %o, want 0600", p, info.Mode().Perm())
		}
	}

	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Accounts) != 1 || state.Accounts[0].Number != 1 || !bytes.Contains(state.Accounts[0].OAuth, []byte(marker)) {
		t.Errorf("read back %+v", state.Accounts)
	}
}

func TestAnotherKeyCannotOpenTheVault(t *testing.T) {
	store, paths := tempStore(t)
	_ = store.Update(context.Background(), func(st *State) error {
		st.Upsert(Account{OAuth: json.RawMessage(`{}`)})

		return nil
	})
	if err := os.Remove(paths.KeyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := createKey(paths.KeyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(); err == nil {
		t.Fatal("a vault opened with a key that is not its own")
	}
}

func TestAKeyReadableByOthersIsRefused(t *testing.T) {
	store, paths := tempStore(t)
	_ = store.Update(context.Background(), func(st *State) error { return nil })
	if err := os.Chmod(paths.KeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(); err == nil {
		t.Fatal("a world-readable key was used")
	}
}

func TestAFailedUpdateWritesNothing(t *testing.T) {
	store, paths := tempStore(t)
	boom := errors.New("boom")
	if err := store.Update(context.Background(), func(st *State) error {
		st.Upsert(Account{OAuth: json.RawMessage(`{}`)})

		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(paths.VaultFile); !os.IsNotExist(err) {
		t.Error("a failed update wrote the vault")
	}
}

func TestResolveNumberThenAliasThenEmail(t *testing.T) {
	st := &State{Accounts: []Account{
		{Number: 1, Alias: "work", Email: "w@example.invalid"},
		{Number: 2, Alias: "home", Email: "h@example.invalid"},
		{Number: 3, Email: "dup@example.invalid"},
		{Number: 4, Email: "dup@example.invalid"},
	}}
	for ref, want := range map[string]int{"2": 2, "work": 1, "h@example.invalid": 2} {
		got, err := st.Resolve(ref)
		if err != nil || got.Number != want {
			t.Errorf("Resolve(%q) = %v, %v; want %d", ref, got, err, want)
		}
	}
	if _, err := st.Resolve("dup@example.invalid"); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("ambiguous e-mail: %v", err)
	}
	if _, err := st.Resolve("9"); !errors.Is(err, ErrNoSuchAccount) {
		t.Errorf("missing slot: %v", err)
	}
}

func TestUpsertRevivesTheSameAccountInsteadOfATwin(t *testing.T) {
	st := &State{}
	first, created := st.Upsert(Account{AccountUUID: "u1", Alias: "work", OAuth: json.RawMessage(`{"v":1}`)})
	if !created || first.Number != 1 {
		t.Fatalf("first = %+v %v", first, created)
	}
	st.Accounts[0].Quarantined = true
	again, created := st.Upsert(Account{AccountUUID: "u1", OAuth: json.RawMessage(`{"v":2}`)})
	if created || again.Number != 1 || again.Alias != "work" || again.Quarantined || string(again.OAuth) != `{"v":2}` {
		t.Errorf("again = %+v %v", again, created)
	}
	other, created := st.Upsert(Account{AccountUUID: "u2", OAuth: json.RawMessage(`{}`)})
	if !created || other.Number != 2 {
		t.Errorf("other = %+v", other)
	}
}

func TestValidateAlias(t *testing.T) {
	st := &State{Accounts: []Account{{Number: 1, Alias: "work", Email: "w@example.invalid"}}}
	for _, bad := range []string{"3", "work", "w@example.invalid"} {
		if err := st.ValidateAlias(bad, 0); err == nil {
			t.Errorf("alias %q accepted", bad)
		}
	}
	if err := st.ValidateAlias("work", 1); err != nil {
		t.Errorf("a slot's own alias refused: %v", err)
	}
}

func TestRemoveDropsItsDeliveries(t *testing.T) {
	st := &State{Accounts: []Account{{Number: 1}, {Number: 2}}}
	st.RecordDelivery("/a", 1)
	st.RecordDelivery("/b", 2)
	st.RecordDelivery("/a", 2)
	if len(st.Deliveries) != 2 || st.Deliveries[0].Account != 2 {
		t.Fatalf("deliveries = %+v", st.Deliveries)
	}
	st.Remove(2)
	if len(st.Deliveries) != 0 || len(st.Accounts) != 1 {
		t.Errorf("after remove: %+v %+v", st.Accounts, st.Deliveries)
	}
}

// A fresh login of a quarantined account revives it whole: the record of the
// failures that led there goes with the quarantine, or `list` would keep
// saying the account is failing after the operator fixed it.
func TestALoginClearsTheRenewalFailures(t *testing.T) {
	st := &State{Version: stateVersion}
	at := time.UnixMilli(1_900_000_000_000)
	slot, _ := st.Upsert(Account{AccountUUID: "u", OAuth: json.RawMessage(`{}`)})
	slot.Quarantined, slot.QuarantinedAt, slot.NotifiedAt = true, &at, &at
	slot.LastRenewError, slot.ConsecutiveFailures, slot.LastRenewedAt = "invalid_grant", 3, &at

	revived, created := st.Upsert(Account{AccountUUID: "u", OAuth: json.RawMessage(`{"new":1}`)})
	if created {
		t.Fatal("a second login of the same account made a twin")
	}
	if revived.Quarantined || revived.QuarantinedAt != nil || revived.NotifiedAt != nil ||
		revived.LastRenewError != "" || revived.ConsecutiveFailures != 0 {
		t.Errorf("revived slot still carries its failures: %+v", revived)
	}
	if revived.LastRenewedAt == nil {
		t.Error("the last successful renewal was forgotten; it is history, not a failure")
	}
}

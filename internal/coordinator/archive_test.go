package coordinator

// Story 003, task 2.1 -- archiveOutgoing, the five live-credential cases
// (R3.1, R3.2, R3.3, R3.4, R3.5, R3.7).
//
// Contract under test (tasks.md 2.1, design.md):
//
//	archiveOutgoing(state *vault.State, target platform.ClaudeTarget,
//	    live, global credential.Document, incoming vault.Account) (archiveResult, error)
//	archiveResult{VaultChanged bool; Adopted *int; Outgoing *int}
//
// live is the host .credentials.json, global its global config, both as read
// under the locks. archiveOutgoing mutates state; the caller persists it when
// VaultChanged. Identity rules are tested hostile-half first: what must NOT
// collapse, what must NOT split, then the plain case.

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

var archiveTarget = platform.ClaudeTarget{ConfigDir: "/home/u/.claude", GlobalConfig: "/home/u/.claude.json"}

func archiveAccount(number int, uuid, email, fill string, expiresIn time.Duration) vault.Account {
	return vault.Account{
		Number:      number,
		AccountUUID: uuid,
		Email:       email,
		OAuth:       fullOAuth(fill, testNow.Add(expiresIn)),
		Identity:    identityOf(uuid, email),
	}
}

func archiveDoc(t *testing.T, v map[string]any) credential.Document {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := credential.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	return doc
}

func stateBytes(t *testing.T, st *vault.State) string {
	t.Helper()
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

// --- full credential (has refreshToken) -------------------------------------

func TestArchiveOutgoingAdoptsAnUnknownFullCredential(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	st := &vault.State{Version: 1, Accounts: []vault.Account{a}}
	liveBlockX := fullOAuth("x", testNow.Add(3*time.Hour))
	identityX := identityOf("acct-x", "x@example.invalid")
	live := archiveDoc(t, hostCreds(liveBlockX))
	global := archiveDoc(t, hostGlobal(identityX))

	res, err := archiveOutgoing(st, archiveTarget, live, global, a)
	if err != nil {
		t.Fatal(err)
	}
	if !res.VaultChanged || res.Adopted == nil {
		t.Fatalf("result = {VaultChanged:%v Adopted:%v}, want the host login adopted", res.VaultChanged, intOrNil(res.Adopted))
	}
	adopted := accountByUUID(st, "acct-x")
	if adopted == nil {
		t.Fatal("the host's own login is not in the vault: its refresh token would be lost by the switch (I-4)")
	}
	if adopted.Number != *res.Adopted {
		t.Errorf("Adopted = %d, but the slot holding acct-x is %d", *res.Adopted, adopted.Number)
	}
	if adopted.Number == a.Number {
		t.Error("the host login was stored over the incoming account's slot")
	}
	if !sameJSON(t, adopted.OAuth, liveBlockX) {
		t.Error("the adopted slot does not hold the live claudeAiOauth block as read")
	}
	if vaultTokens(t, adopted).RefreshToken != token("sk-ant-ort01-", "x") {
		t.Error("the adopted slot lost the host's refresh token")
	}
	if !sameJSON(t, adopted.Identity, identityX) || adopted.Email != "x@example.invalid" {
		t.Errorf("adopted identity = %s, email %q, want the live oauthAccount", adopted.Identity, adopted.Email)
	}
	// R3.5: only oauthAccount comes from the global config.
	for _, key := range []string{"projects", "userID", "machine-synthetic-1", "hasCompletedOnboarding", "pluginSecrets", "mcpOAuth"} {
		if strings.Contains(stateBytes(t, st), key) {
			t.Errorf("the vault took %q from the host files; only oauthAccount and claudeAiOauth belong there", key)
		}
	}
}

// Hostile half (collapse): two vault accounts share an e-mail. A live login of
// the second, or of a third account with the same e-mail, must not land on the
// first -- a full credential is identified by accountUuid, never by e-mail.
func TestArchiveOutgoingNeverCollapsesAccountsThatShareAnEmail(t *testing.T) {
	one := archiveAccount(1, "acct-u1", "op@example.invalid", "a", 2*time.Hour)
	two := archiveAccount(2, "acct-u2", "op@example.invalid", "b", 2*time.Hour)

	t.Run("a newer login of the second account updates the second", func(t *testing.T) {
		st := &vault.State{Version: 1, Accounts: []vault.Account{one, two}}
		newer := fullOAuth("c", testNow.Add(8*time.Hour))
		live := archiveDoc(t, hostCreds(newer))
		global := archiveDoc(t, hostGlobal(identityOf("acct-u2", "op@example.invalid")))

		if _, err := archiveOutgoing(st, archiveTarget, live, global, one); err != nil {
			t.Fatal(err)
		}
		if len(st.Accounts) != 2 {
			t.Fatalf("%d slots, want 2", len(st.Accounts))
		}
		if !sameJSON(t, accountByUUID(st, "acct-u1").OAuth, one.OAuth) {
			t.Error("account 1 was overwritten by account 2's login because they share an e-mail")
		}
		if !sameJSON(t, accountByUUID(st, "acct-u2").OAuth, newer) {
			t.Error("account 2 did not receive its own newer login")
		}
	})

	t.Run("a login of a third account with the same e-mail is a new slot", func(t *testing.T) {
		st := &vault.State{Version: 1, Accounts: []vault.Account{one, two}}
		live := archiveDoc(t, hostCreds(fullOAuth("d", testNow.Add(8*time.Hour))))
		global := archiveDoc(t, hostGlobal(identityOf("acct-u3", "op@example.invalid")))

		res, err := archiveOutgoing(st, archiveTarget, live, global, one)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Accounts) != 3 || accountByUUID(st, "acct-u3") == nil {
			t.Fatalf("slots = %d, want a third slot for acct-u3", len(st.Accounts))
		}
		if res.Adopted == nil || *res.Adopted != accountByUUID(st, "acct-u3").Number {
			t.Errorf("Adopted = %v, want the new slot's number", intOrNil(res.Adopted))
		}
		if !sameJSON(t, accountByUUID(st, "acct-u1").OAuth, one.OAuth) || !sameJSON(t, accountByUUID(st, "acct-u2").OAuth, two.OAuth) {
			t.Error("an existing slot sharing the e-mail was modified")
		}
	})
}

// Hostile half (split): the same accountUuid under a changed e-mail is the same
// account and must not become a twin slot.
func TestArchiveOutgoingNeverSplitsOneAccountWhoseEmailChanged(t *testing.T) {
	x := archiveAccount(2, "acct-x", "old@example.invalid", "x", 1*time.Hour)
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	st := &vault.State{Version: 1, Accounts: []vault.Account{a, x}}
	newer := fullOAuth("y", testNow.Add(8*time.Hour))
	live := archiveDoc(t, hostCreds(newer))
	global := archiveDoc(t, hostGlobal(identityOf("acct-x", "new@example.invalid")))

	if _, err := archiveOutgoing(st, archiveTarget, live, global, a); err != nil {
		t.Fatal(err)
	}
	if len(st.Accounts) != 2 {
		t.Fatalf("%d slots, want 2: one account was split into two because its e-mail changed", len(st.Accounts))
	}
	if got := accountByUUID(st, "acct-x"); got == nil || got.Number != 2 || !sameJSON(t, got.OAuth, newer) {
		t.Errorf("slot acct-x missing, renumbered or not holding the newer login (found: %v)", got != nil)
	}
}

// R3.2: a full credential the vault already has keeps whichever copy expires
// later. Hostile half first: a STALE live login must not overwrite a vault copy
// the timer renewed (its refresh token is the consumed one).
func TestArchiveOutgoingKeepsTheCopyThatExpiresLater(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)

	t.Run("the vault copy is newer: the live one is dropped", func(t *testing.T) {
		x := archiveAccount(2, "acct-x", "x@example.invalid", "z", 8*time.Hour)
		st := &vault.State{Version: 1, Accounts: []vault.Account{a, x}}
		live := archiveDoc(t, hostCreds(fullOAuth("x", testNow.Add(1*time.Hour))))
		global := archiveDoc(t, hostGlobal(identityOf("acct-x", "x@example.invalid")))
		before := stateBytes(t, st)

		res, err := archiveOutgoing(st, archiveTarget, live, global, a)
		if err != nil {
			t.Fatal(err)
		}
		if res.VaultChanged {
			t.Error("VaultChanged = true although the vault copy expires later")
		}
		if stateBytes(t, st) != before {
			t.Error("a stale live login overwrote the renewed vault copy")
		}
	})

	t.Run("the live copy is newer: it replaces the vault one", func(t *testing.T) {
		x := archiveAccount(2, "acct-x", "x@example.invalid", "z", 1*time.Hour)
		st := &vault.State{Version: 1, Accounts: []vault.Account{a, x}}
		newer := fullOAuth("x", testNow.Add(8*time.Hour))
		live := archiveDoc(t, hostCreds(newer))
		global := archiveDoc(t, hostGlobal(identityOf("acct-x", "x@example.invalid")))

		res, err := archiveOutgoing(st, archiveTarget, live, global, a)
		if err != nil {
			t.Fatal(err)
		}
		if !res.VaultChanged {
			t.Error("VaultChanged = false although the live copy expires later")
		}
		if got := accountByUUID(st, "acct-x"); !sameJSON(t, got.OAuth, newer) || len(st.Accounts) != 2 {
			t.Errorf("slot acct-x does not hold the newer live login (slots: %d)", len(st.Accounts))
		}
	})

	t.Run("a former successor may still have a copy: the arbiter hears of the newer login", func(t *testing.T) {
		x := archiveAccount(2, "acct-x", "x@example.invalid", "z", 1*time.Hour)
		x.Copy = vault.CopyState{Version: 4}
		st := &vault.State{Version: 1, Arbiter: "https://arbiter.example.invalid", Accounts: []vault.Account{a, x}}
		live := archiveDoc(t, hostCreds(fullOAuth("x", testNow.Add(8*time.Hour))))
		global := archiveDoc(t, hostGlobal(identityOf("acct-x", "x@example.invalid")))
		if _, err := archiveOutgoing(st, archiveTarget, live, global, a); err != nil {
			t.Fatal(err)
		}
		if got := accountByUUID(st, "acct-x").Copy; got != (vault.CopyState{Version: 4, Fresh: true}) {
			t.Errorf("copy = %+v, want a login still to be announced", got)
		}
	})
}

// --- badge (no refreshToken) ------------------------------------------------

// R3.3, R3.7 and the order of the three keys: token, then this target's
// delivery record, then accountUuid. Hostile rows first.
func TestArchiveOutgoingRecognisesABadgeByTokenThenDeliveryThenUUID(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	b := archiveAccount(2, "acct-b", "b@example.invalid", "b", 8*time.Hour)
	revoked := token("sk-ant-oat01-", "q") // a token a renewal replaced: matches no account

	cases := []struct {
		name       string
		badgeToken string
		identity   json.RawMessage
		deliveries []vault.Delivery
		want       int
	}{
		{
			name:       "the token wins over a stale delivery record",
			badgeToken: token("sk-ant-oat01-", "a"),
			identity:   identityOf("acct-b", "b@example.invalid"),
			deliveries: []vault.Delivery{{ConfigDir: archiveTarget.ConfigDir, Account: 2}},
			want:       1,
		},
		{
			name:       "a revoked token: the delivery record wins over the accountUuid",
			badgeToken: revoked,
			identity:   identityOf("acct-a", "a@example.invalid"),
			deliveries: []vault.Delivery{{ConfigDir: archiveTarget.ConfigDir, Account: 2}},
			want:       2,
		},
		{
			name:       "a revoked token and no global identity: the delivery record",
			badgeToken: revoked,
			identity:   nil,
			deliveries: []vault.Delivery{{ConfigDir: archiveTarget.ConfigDir, Account: 2}},
			want:       2,
		},
		{
			name:       "a revoked token and no delivery for this target: the accountUuid",
			badgeToken: revoked,
			identity:   identityOf("acct-b", "b@example.invalid"),
			deliveries: []vault.Delivery{{ConfigDir: "/jail/claude", Account: 1}},
			want:       2,
		},
		{
			name:       "the current token of an account",
			badgeToken: token("sk-ant-oat01-", "b"),
			identity:   identityOf("acct-b", "b@example.invalid"),
			want:       2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &vault.State{Version: 1, Accounts: []vault.Account{a, b}, Deliveries: tc.deliveries}
			live := archiveDoc(t, hostCreds(badgeOAuth(tc.badgeToken, testNow.Add(2*time.Hour))))
			global := archiveDoc(t, hostGlobal(tc.identity))
			before := stateBytes(t, st)

			res, err := archiveOutgoing(st, archiveTarget, live, global, a)
			if err != nil {
				t.Fatalf("a badge of a vault account was refused: %v", err)
			}
			if res.Outgoing == nil || *res.Outgoing != tc.want {
				t.Errorf("Outgoing = %v, want %d", intOrNil(res.Outgoing), tc.want)
			}
			if res.VaultChanged || res.Adopted != nil {
				t.Errorf("a badge was archived (VaultChanged %v, Adopted %v): a badge cannot be archived", res.VaultChanged, intOrNil(res.Adopted))
			}
			if stateBytes(t, st) != before {
				t.Error("recognising a badge modified the vault state")
			}
		})
	}
}

// R3.4, hostile: a badge that only RESEMBLES a vault account by each of the
// three keys -- a token one character off, a delivery record for a sibling
// directory, an unknown accountUuid -- is someone else's and is refused.
func TestArchiveOutgoingRefusesABadgeNoAccountMatches(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	b := archiveAccount(2, "acct-b", "b@example.invalid", "b", 8*time.Hour)
	tokenA := token("sk-ant-oat01-", "a")
	nearA := tokenA[:len(tokenA)-1] + "b"
	st := &vault.State{
		Version:  1,
		Accounts: []vault.Account{a, b},
		Deliveries: []vault.Delivery{
			{ConfigDir: archiveTarget.ConfigDir + "-work", Account: 1},
			{ConfigDir: filepath.Join(archiveTarget.ConfigDir, "nested"), Account: 2},
		},
	}
	live := archiveDoc(t, hostCreds(badgeOAuth(nearA, testNow.Add(2*time.Hour))))
	global := archiveDoc(t, hostGlobal(identityOf("acct-unknown-9", "intruder@example.invalid")))
	before := stateBytes(t, st)

	_, err := archiveOutgoing(st, archiveTarget, live, global, b)
	if !errors.Is(err, ErrUnknownBadge) {
		t.Fatalf("err = %v, want ErrUnknownBadge", err)
	}
	if !strings.Contains(err.Error(), archiveTarget.ConfigDir) {
		t.Errorf("err = %v, want it to name the target directory", err)
	}
	if strings.Contains(err.Error(), "intruder") {
		t.Error("the error carries the e-mail's local part")
	}
	noTokenIn(t, "the unknown-badge error", err.Error())
	if stateBytes(t, st) != before {
		t.Error("a refused badge modified the vault state")
	}
}

// --- unreadable credential, no credential ---------------------------------

// An unreadable account block is refused with the state untouched; an absent
// one is "nothing to archive" -- the zero result, nothing refused.
func TestArchiveOutgoingWithoutAUsableCredential(t *testing.T) {
	a := archiveAccount(1, "acct-a", "a@example.invalid", "a", 8*time.Hour)

	t.Run("an account block that is not an object is refused", func(t *testing.T) {
		st := &vault.State{Version: 1, Accounts: []vault.Account{a}}
		live := archiveDoc(t, map[string]any{"claudeAiOauth": "sk-ant-oat01-truncated"})
		before := stateBytes(t, st)

		_, err := archiveOutgoing(st, archiveTarget, live, archiveDoc(t, hostGlobal(nil)), a)
		if err == nil {
			t.Fatal("an account block that is not an object was accepted")
		}
		noTokenIn(t, "the parse error", err.Error())
		if stateBytes(t, st) != before {
			t.Error("an unreadable block modified the vault state")
		}
	})

	for name, live := range map[string]credential.Document{
		"no credentials file":      nil,
		"no claudeAiOauth block":   archiveDoc(t, hostCreds(nil)),
		"an empty credentials doc": archiveDoc(t, map[string]any{}),
	} {
		t.Run(name+" archives nothing", func(t *testing.T) {
			st := &vault.State{Version: 1, Accounts: []vault.Account{a}}
			before := stateBytes(t, st)
			res, err := archiveOutgoing(st, archiveTarget, live, archiveDoc(t, hostGlobal(nil)), a)
			if err != nil {
				t.Fatal(err)
			}
			if res.VaultChanged || res.Adopted != nil || res.Outgoing != nil {
				t.Errorf("result = {%v %v %v}, want the zero result", res.VaultChanged, intOrNil(res.Adopted), intOrNil(res.Outgoing))
			}
			if stateBytes(t, st) != before {
				t.Error("the state changed with nothing to archive")
			}
		})
	}
}

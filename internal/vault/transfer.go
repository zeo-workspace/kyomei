package vault

import (
	"errors"
	"fmt"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

// ErrExported reports an account whose refresh token left with a full export.
// Renewing it here could consume the token the other vault now holds, or be
// refused because that vault already did -- either way one side is logged
// out. The CLI maps it to exit 3: blocked until a human decides.
var ErrExported = errors.New("vault: the account was exported with its refresh token; restore it here or run `kyomei reactivate`")

// Outcome is what Restore did with one exported account.
type Outcome string

const (
	// Added: the vault had no such account; it got a new slot.
	Added Outcome = "added"
	// Replaced: the slot took the incoming tokens.
	Replaced Outcome = "replaced"
	// Kept: the slot already held something at least as good, and was left
	// alone. Reason says why.
	Kept Outcome = "kept"
)

// Restored is the result of restoring one account.
type Restored struct {
	Number  int     `json:"number"`
	Email   string  `json:"email,omitempty"`
	Outcome Outcome `json:"outcome"`
	Reason  string  `json:"reason,omitempty"`
}

// HasRefreshToken reports whether the slot can renew itself: false for an
// account restored from an access-only export.
func (a Account) HasRefreshToken() bool {
	tokens, err := credential.ReadTokens(a.OAuth)

	return err == nil && tokens.RefreshToken != ""
}

// ExportAccount returns the travelling part of a slot for an export of kind.
// An access-only export strips the refresh token the way a badge does (I-2).
func ExportAccount(a Account, kind ExportKind) (ExportedAccount, error) {
	if a.ExportedAt != nil {
		return ExportedAccount{}, fmt.Errorf("account %d: %w", a.Number, ErrExported)
	}
	oauth := a.OAuth
	switch kind {
	case ExportFull:
		if !a.HasRefreshToken() {
			return ExportedAccount{}, fmt.Errorf("account %d: %w", a.Number, credential.ErrNoRefreshToken)
		}
	case ExportAccessOnly:
		badge, err := credential.Badge(a.OAuth)
		if err != nil {
			return ExportedAccount{}, fmt.Errorf("account %d: %w", a.Number, err)
		}
		oauth = badge
	default:
		return ExportedAccount{}, fmt.Errorf("vault: unknown export kind %q", kind)
	}

	return ExportedAccount{
		Alias: a.Alias, Email: a.Email, AccountUUID: a.AccountUUID, OAuth: oauth, Identity: a.Identity,
	}, nil
}

// MarkExported records that number's refresh token left with a full export
// and drops its deliveries: the redelivery timer would otherwise try to renew
// it every hour. It returns the directories dropped; their badges keep
// working until they expire.
func (st *State) MarkExported(number int, at time.Time) []string {
	for i := range st.Accounts {
		if st.Accounts[i].Number == number {
			at := at.UTC()
			st.Accounts[i].ExportedAt = &at
		}
	}
	var dropped []string
	kept := st.Deliveries[:0]
	for _, d := range st.Deliveries {
		if d.Account == number {
			dropped = append(dropped, d.ConfigDir)

			continue
		}
		kept = append(kept, d)
	}
	st.Deliveries = kept

	return dropped
}

// Restore merges one exported account into the vault. The rule is that a
// renewable slot is never downgraded and a newer token is never replaced by
// an older one:
//
//   - no matching slot: a new one, with the alias if no other slot answers to it;
//   - the slot was exported from here: it takes the incoming account back;
//   - an access-only account never replaces a slot that has a refresh token;
//   - otherwise the access token that expires later wins -- it is the one
//     renewed last, so its refresh token is the live one.
func (st *State) Restore(in ExportedAccount, kind ExportKind) (Restored, error) {
	incoming, err := credential.ReadTokens(in.OAuth)
	if err != nil {
		return Restored{}, fmt.Errorf("restoring %s: %w", orUnknown(in.Email), err)
	}
	if kind == ExportFull && incoming.RefreshToken == "" {
		return Restored{}, fmt.Errorf("restoring %s: %w", orUnknown(in.Email), credential.ErrNoRefreshToken)
	}
	if kind == ExportAccessOnly && incoming.RefreshToken != "" {
		// SealBundle's caller strips it; a file that still has one was not
		// written by kyomei and is not trusted to say what it is.
		return Restored{}, fmt.Errorf("restoring %s: an access-only export carries a refresh token", orUnknown(in.Email))
	}

	existing := st.match(in)
	if existing == nil {
		slot := Account{Email: in.Email, AccountUUID: in.AccountUUID, OAuth: in.OAuth, Identity: in.Identity}
		if st.ValidateAlias(in.Alias, 0) == nil {
			slot.Alias = in.Alias
		}
		stored, _ := st.Upsert(slot)

		return Restored{Number: stored.Number, Email: stored.Email, Outcome: Added}, nil
	}

	result := Restored{Number: existing.Number, Email: existing.Email, Outcome: Kept}
	switch {
	case existing.ExportedAt != nil && kind == ExportFull:
		// The round trip back: the other vault exported it in turn.
	case kind == ExportAccessOnly && existing.HasRefreshToken():
		result.Reason = "the vault can renew this account; an access-only export would downgrade it"

		return result, nil
	default:
		current, err := credential.ReadTokens(existing.OAuth)
		if err == nil && current.ExpiresAtMillis >= incoming.ExpiresAtMillis {
			result.Reason = "the vault's token is as new or newer"

			return result, nil
		}
	}

	existing.OAuth = in.OAuth
	if len(in.Identity) > 0 {
		existing.Identity = in.Identity
	}
	if in.Email != "" {
		existing.Email = in.Email
	}
	existing.ExportedAt = nil
	existing.Copy = st.CopyOfNewLogin(*existing)
	existing.Quarantined = false
	existing.QuarantinedAt = nil
	existing.LastRenewError = ""
	existing.ConsecutiveFailures = 0
	existing.NotifiedAt = nil
	result.Email = existing.Email
	result.Outcome = Replaced

	return result, nil
}

// Reactivate clears the exported mark of ref's slot and reports its number.
func (st *State) Reactivate(ref string) (int, error) {
	account, err := st.Resolve(ref)
	if err != nil {
		return 0, err
	}
	if account.ExportedAt == nil {
		return account.Number, fmt.Errorf("account %d was not exported", account.Number)
	}
	account.ExportedAt = nil

	return account.Number, nil
}

// match finds the slot an exported account belongs to: by accountUuid when
// both sides have one, by e-mail otherwise.
func (st *State) match(in ExportedAccount) *Account {
	for i := range st.Accounts {
		a := &st.Accounts[i]
		if in.AccountUUID != "" && a.AccountUUID != "" {
			if a.AccountUUID == in.AccountUUID {
				return a
			}

			continue
		}
		if in.Email != "" && a.Email == in.Email {
			return a
		}
	}

	return nil
}

func orUnknown(email string) string {
	if email == "" {
		return "an account with no e-mail"
	}

	return email
}

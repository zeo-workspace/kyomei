package coordinator

import (
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrUnknownBadge reports a live badge that no vault account matches by its
// access token, by this target's delivery record or by its accountUuid. A
// badge carries no refresh token, so it cannot be archived; overwriting it
// would silently take someone else's delivery away.
var ErrUnknownBadge = errors.New("coordinator: the live credential is a badge of an account this vault does not know")

// archiveResult is what archiveOutgoing decided about the live login.
type archiveResult struct {
	// VaultChanged is set when state was modified and must be written before
	// anything touches the host files.
	VaultChanged bool
	// Adopted is the slot a previously unknown full credential was stored in.
	Adopted *int
	// Outgoing is the vault account whose badge the target held.
	Outgoing *int
}

// archiveOutgoing classifies the live claudeAiOauth block of target (step 3 of
// the switch, design.md) and makes sure the outgoing login survives the write
// that follows. live and global are the target's credentials and global
// config as re-read under the locks; state is mutated in place and the caller
// persists it when VaultChanged. Only oauthAccount is taken from global (I-8).
//
// incoming is the account about to be written; it does not change how the
// outgoing login is classified -- a host already holding incoming's login is
// handled by the same rules -- and is kept in the signature for the caller's
// symmetry with switchLocked.
func archiveOutgoing(state *vault.State, target platform.ClaudeTarget, live, global credential.Document, incoming vault.Account) (archiveResult, error) {
	_ = incoming

	block, err := credential.Account(live)
	if errors.Is(err, credential.ErrNoAccount) {
		return archiveResult{}, nil
	}
	if err != nil {
		return archiveResult{}, fmt.Errorf("%s: %w", target.ConfigDir, err)
	}
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		return archiveResult{}, fmt.Errorf("%s: reading the live credential: %w", target.ConfigDir, err)
	}
	identity, raw, err := liveIdentity(global)
	if err != nil {
		return archiveResult{}, fmt.Errorf("%s: %w", target.GlobalConfig, err)
	}

	if tokens.RefreshToken != "" {
		return archiveFull(state, block, tokens, identity, raw)
	}

	number, ok := matchBadge(state, target, tokens.AccessToken, identity.AccountUUID)
	if !ok {
		return archiveResult{}, fmt.Errorf("%s: %w", target.ConfigDir, ErrUnknownBadge)
	}

	return archiveResult{Outgoing: &number}, nil
}

// archiveFull stores a full credential -- one carrying its refresh token --
// so the switch cannot lose it. A login is identified by accountUuid, the key
// vault.State.Upsert uses, never by e-mail: two accounts may share one, and
// one account may change it.
func archiveFull(state *vault.State, block []byte, tokens credential.Tokens, identity credential.Identity, raw []byte) (archiveResult, error) {
	login := vault.Account{
		Email:       identity.EmailAddress,
		AccountUUID: identity.AccountUUID,
		OAuth:       block,
		Identity:    raw,
	}

	known := accountByUUIDIn(state, identity.AccountUUID)
	if known == nil && identity.AccountUUID == "" {
		// No accountUuid to key on (a global config without oauthAccount):
		// the refresh token itself says whether this login is already stored.
		// Without this, every call would add another slot holding the same
		// refresh token, and renewing one would quarantine the others.
		known = accountByRefreshToken(state, tokens.RefreshToken)
	}
	if known != nil {
		stored, err := credential.ReadTokens(known.OAuth)
		if err != nil {
			return archiveResult{}, fmt.Errorf("vault account %d: %w", known.Number, err)
		}
		// Newer wins (I-4, I-12): the timer may have renewed the vault copy
		// since this login was written, which consumed the live refresh token.
		// A slot handed out (`restore --host`, `export`) also takes a login as
		// old as its own -- the very one it handed out: the vault stopped
		// renewing it, so the live copy is the one in use, and taking it back
		// is what lets the slot renew again. An older one is still refused.
		older := tokens.ExpiresAtMillis < stored.ExpiresAtMillis
		same := tokens.ExpiresAtMillis == stored.ExpiresAtMillis
		if older || (same && known.ExportedAt == nil) {
			return archiveResult{}, nil
		}
		// The matched slot is updated in place, never through Upsert: with no
		// accountUuid, Upsert would append a twin of the slot just matched
		// (audit 2026-11-30, validation fixes round 1).
		known.OAuth = block
		if raw != nil {
			known.Identity = raw
			known.Email = identity.EmailAddress
		}
		known.Quarantined = false
		known.ExportedAt = nil
		known.Copy = state.CopyOfNewLogin(*known)

		return archiveResult{VaultChanged: true}, nil
	}

	slot, _ := state.Upsert(login)
	number := slot.Number

	return archiveResult{VaultChanged: true, Adopted: &number}, nil
}

// matchBadge finds the vault account a badge belongs to: by its access token
// first; then by the delivery recorded for this exact directory -- a renewal
// revokes the old token, so a badge left behind by one matches no current
// token; then by the global config's accountUuid.
func matchBadge(state *vault.State, target platform.ClaudeTarget, accessToken, accountUUID string) (int, bool) {
	for _, a := range state.Accounts {
		current, err := credential.ReadTokens(a.OAuth)
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(current.AccessToken), []byte(accessToken)) == 1 {
			return a.Number, true
		}
	}
	for _, d := range state.Deliveries {
		if d.ConfigDir == target.ConfigDir && accountByNumber(state, d.Account) {
			return d.Account, true
		}
	}
	if known := accountByUUIDIn(state, accountUUID); known != nil {
		return known.Number, true
	}

	return 0, false
}

// liveIdentity reads the oauthAccount block of a global config; an absent
// document or block is the zero identity.
func liveIdentity(global credential.Document) (credential.Identity, []byte, error) {
	raw, ok := global.Get(credential.IdentityKey)
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return credential.Identity{}, nil, nil
	}
	identity, err := credential.ReadIdentity(raw)
	if err != nil {
		return credential.Identity{}, nil, err
	}

	return identity, raw, nil
}

func accountByUUIDIn(state *vault.State, uuid string) *vault.Account {
	if uuid == "" {
		return nil
	}
	for i := range state.Accounts {
		if state.Accounts[i].AccountUUID == uuid {
			return &state.Accounts[i]
		}
	}

	return nil
}

func accountByRefreshToken(state *vault.State, refreshToken string) *vault.Account {
	for i := range state.Accounts {
		stored, err := credential.ReadTokens(state.Accounts[i].OAuth)
		if err != nil || stored.RefreshToken == "" {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(stored.RefreshToken), []byte(refreshToken)) == 1 {
			return &state.Accounts[i]
		}
	}

	return nil
}

func accountByNumber(state *vault.State, number int) bool {
	for _, a := range state.Accounts {
		if a.Number == number {
			return true
		}
	}

	return false
}

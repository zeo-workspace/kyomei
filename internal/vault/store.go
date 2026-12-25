package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// stateVersion is the version of the decrypted document, separate from the
// envelope's: the cipher and the account model can change independently.
const stateVersion = 1

// State is the decrypted vault.
type State struct {
	Version    int        `json:"version"`
	Accounts   []Account  `json:"accounts"`
	Deliveries []Delivery `json:"deliveries"`

	// Epoch is the coordinator's fencing token (I-10): kyomeid increments it
	// on every start, every badge it hands a member carries it, and a member
	// refuses a badge with an epoch lower than the highest it has seen.
	Epoch uint64 `json:"epoch,omitempty"`
	// Members are the machines this vault serves badges to over the wire.
	Members []Member `json:"members,omitempty"`
	// Invites are joins approved in advance, waiting to be redeemed.
	Invites []Invite `json:"invites,omitempty"`
	// CoordinatorKey is the Ed25519 seed this coordinator signs its answers
	// with (EnsureCoordinatorKey). PublicURL is the address members use,
	// recorded by kyomeid from --public-url so that `team invite` knows it.
	CoordinatorKey []byte `json:"coordinatorKey,omitempty"`
	PublicURL      string `json:"publicUrl,omitempty"`
	// Baton is the renewal lease of the coordinator serving this vault
	// (coordinator/baton.go). It describes this machine now, so a backup does
	// not carry it.
	Baton *Baton `json:"baton,omitempty"`

	// Arbiter is the arbiter's address, recorded by the coordinator that uses
	// one: every process on this machine asks it before renewing an account a
	// successor holds a copy of (successors.go).
	Arbiter string `json:"arbiter,omitempty"`
	// ArbiterID is what that arbiter calls itself. The versions of the copies
	// are its: another one, or the same after losing its memory, knows none.
	ArbiterID string `json:"arbiterId,omitempty"`
	// CopyKey is the X25519 private key a successor seals the accounts it
	// renewed to (EnsureCopyKey).
	CopyKey []byte `json:"copyKey,omitempty"`
	// Standby is set in a successor's own vault, where every account is a copy
	// (successors.go).
	Standby *Standby `json:"standby,omitempty"`
}

// Baton is who may renew, and until when.
type Baton struct {
	Holder    string    `json:"holder"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Epoch is the one an arbiter's lease was given under.
	Epoch uint64 `json:"epoch,omitempty"`
}

// Account is one slot. OAuth is the claudeAiOauth block exactly as Claude Code
// wrote it, refresh token included -- this is the one place it is kept.
// Identity is the oauthAccount block of .claude.json (I-8).
type Account struct {
	Number      int             `json:"number"`
	Alias       string          `json:"alias,omitempty"`
	Email       string          `json:"email,omitempty"`
	AccountUUID string          `json:"accountUuid,omitempty"`
	OAuth       json.RawMessage `json:"oauth"`
	Identity    json.RawMessage `json:"identity,omitempty"`

	// Quarantined is set when the refresh token was refused for good
	// (invalid_grant): retrying cannot help, a human must log in again.
	Quarantined bool `json:"quarantined,omitempty"`

	// Renewal health (2026-12-02), written by refresh under the vault lock on
	// every renewal that reached upstream, so `list --json` can tell an
	// account that needs a login from one that is merely idle. All optional:
	// a vault written before them reads as an account with no history.
	QuarantinedAt *time.Time `json:"quarantinedAt,omitempty"`
	LastRenewedAt *time.Time `json:"lastRenewedAt,omitempty"`
	// LastRenewError is the last failure's code (refresh.FailureCode) --
	// never the response body, which may echo a token.
	LastRenewError      string `json:"lastRenewError,omitempty"`
	ConsecutiveFailures int    `json:"consecutiveFailures,omitempty"`
	// NotifiedAt is when the desktop was last told this account needs
	// attention; the CLI tells it at most once a day per account.
	NotifiedAt *time.Time `json:"notifiedAt,omitempty"`

	// ExportedAt is set when a full export carried this account's refresh
	// token to another vault. The token is single-use, so from then on only
	// one of the two may renew: this one stops (ErrExported) until a restore
	// brings the account back or `kyomei reactivate` says the other is gone.
	ExportedAt *time.Time `json:"exportedAt,omitempty"`

	// LongLived marks a slot added from a `claude setup-token` (ROADMAP 3.13): an access token
	// valid for a year, with no refresh token. It is delivered like any badge but never renewed,
	// its usage is never read (the usage endpoint refuses its inference-only scope), and its
	// expiry is kyomei's own count from the day it was added.
	LongLived bool `json:"longLived,omitempty"`

	// Copy is this vault's place among the machines that hold the account's
	// refresh token; zero while only this one does.
	Copy CopyState `json:"copy,omitzero"`
}

// Delivery is a configuration directory that received an account's badge and
// must be rewritten before that badge expires.
type Delivery struct {
	ConfigDir string `json:"configDir"`
	Account   int    `json:"account"`
}

// Store is the vault on disk.
type Store struct {
	paths platform.Paths
}

// New returns the store at paths. Nothing is read until Read or Update.
func New(paths platform.Paths) *Store {
	return &Store{paths: paths}
}

// lock serializes writers. Every mutation -- a renewal persisting a rotated
// token, a new account, a delivery record -- re-reads the file under it, so a
// write never lands on a stale copy (I-4, I-11's serialized persistence).
func (s *Store) lock() platform.DirLock {
	return platform.DirLock{Path: s.paths.VaultFile + ".lock", Stale: 60 * time.Second}
}

// Read returns the current state; an absent vault reads as an empty one.
// It takes no lock: writes are atomic renames, so a read sees a whole file.
func (s *Store) Read() (*State, error) {
	raw, err := platform.ReadFileIfRegular(s.paths.VaultFile)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return &State{Version: stateVersion}, nil
	}
	key, err := loadKey(s.paths.KeyFile, false)
	if err != nil {
		return nil, err
	}
	plaintext, err := open(key, raw)
	if err != nil {
		return nil, err
	}

	var state State
	if err := json.Unmarshal(plaintext, &state); err != nil {
		return nil, fmt.Errorf("vault: decoding the decrypted vault: %w", err)
	}
	if state.Version != stateVersion {
		return nil, fmt.Errorf("%w: state %d", ErrUnsupportedVersion, state.Version)
	}

	return &state, nil
}

// Update runs fn on the current state under the vault lock and writes the
// result back. When fn returns an error nothing is written.
func (s *Store) Update(ctx context.Context, fn func(*State) error) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(s.paths.VaultFile)); err != nil {
		return err
	}
	held, err := s.lock().Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()

	state, err := s.Read()
	if err != nil {
		return err
	}
	if err := fn(state); err != nil {
		return err
	}

	plaintext, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("vault: encoding the state: %w", err)
	}
	key, err := loadKey(s.paths.KeyFile, true)
	if err != nil {
		return err
	}
	sealed, err := seal(key, plaintext)
	if err != nil {
		return err
	}

	return platform.WriteFileAtomic(s.paths.VaultFile, sealed, 0o600)
}

// ErrNoSuchAccount reports a reference that names no slot.
var ErrNoSuchAccount = errors.New("vault: no account matches")

// ErrAmbiguous reports a reference that names more than one slot.
var ErrAmbiguous = errors.New("vault: the reference matches more than one account")

// Resolve finds the slot ref names: a slot number first, then an alias, then
// an e-mail (ROADMAP 0.10). Each step must match exactly one slot.
func (st *State) Resolve(ref string) (*Account, error) {
	if number, ok := parseNumber(ref); ok {
		for i := range st.Accounts {
			if st.Accounts[i].Number == number {
				return &st.Accounts[i], nil
			}
		}
	}
	for _, match := range []func(Account) bool{
		func(a Account) bool { return a.Alias != "" && a.Alias == ref },
		func(a Account) bool { return a.Email != "" && a.Email == ref },
	} {
		var found *Account
		for i := range st.Accounts {
			if !match(st.Accounts[i]) {
				continue
			}
			if found != nil {
				return nil, fmt.Errorf("%w: %q", ErrAmbiguous, ref)
			}
			found = &st.Accounts[i]
		}
		if found != nil {
			return found, nil
		}
	}

	return nil, fmt.Errorf("%w: %q", ErrNoSuchAccount, ref)
}

// Upsert stores a login. A login of an account already in the vault (same
// accountUuid) replaces that slot's tokens and keeps its number and alias, so
// logging in again revives a quarantined slot instead of adding a twin.
func (st *State) Upsert(incoming Account) (*Account, bool) {
	if incoming.AccountUUID != "" {
		for i := range st.Accounts {
			existing := &st.Accounts[i]
			if existing.AccountUUID != incoming.AccountUUID {
				continue
			}
			existing.OAuth = incoming.OAuth
			existing.Identity = incoming.Identity
			existing.Email = incoming.Email
			// A fresh login ends the failures that led here; when the last
			// renewal succeeded stays, it is history rather than a fault.
			existing.Quarantined = false
			existing.QuarantinedAt = nil
			existing.LastRenewError = ""
			existing.ConsecutiveFailures = 0
			existing.NotifiedAt = nil
			// A login is a token family of its own: whatever an export
			// carried away no longer concerns this slot.
			existing.ExportedAt = nil
			existing.Copy = st.CopyOfNewLogin(*existing)
			if incoming.Alias != "" {
				existing.Alias = incoming.Alias
			}

			return existing, false
		}
	}

	next := 1
	for _, a := range st.Accounts {
		next = max(next, a.Number+1)
	}
	incoming.Number = next
	st.Accounts = append(st.Accounts, incoming)

	return &st.Accounts[len(st.Accounts)-1], true
}

// ValidateAlias refuses an alias that a slot number, an e-mail or another
// slot's alias already answers to (ROADMAP 13.1): resolution would become
// order-dependent.
func (st *State) ValidateAlias(alias string, self int) error {
	if alias == "" {
		return nil
	}
	if _, ok := parseNumber(alias); ok {
		return fmt.Errorf("vault: alias %q is a number and would shadow a slot", alias)
	}
	for _, a := range st.Accounts {
		if a.Number == self {
			continue
		}
		if a.Alias == alias || a.Email == alias {
			return fmt.Errorf("vault: alias %q is already used by account %d", alias, a.Number)
		}
	}

	return nil
}

// Remove drops a slot and every delivery made from it. It does not log the
// account out: logout revokes the whole token family (I-6).
func (st *State) Remove(number int) bool {
	for i, a := range st.Accounts {
		if a.Number != number {
			continue
		}
		st.Accounts = append(st.Accounts[:i], st.Accounts[i+1:]...)
		st.dropAccountFromMembers(number)
		kept := st.Deliveries[:0]
		for _, d := range st.Deliveries {
			if d.Account != number {
				kept = append(kept, d)
			}
		}
		st.Deliveries = kept

		return true
	}

	return false
}

// RecordDelivery remembers that dir holds account's badge, replacing what the
// directory held before: one directory, one account.
func (st *State) RecordDelivery(dir string, account int) {
	for i := range st.Deliveries {
		if st.Deliveries[i].ConfigDir == dir {
			st.Deliveries[i].Account = account

			return
		}
	}
	st.Deliveries = append(st.Deliveries, Delivery{ConfigDir: dir, Account: account})
}

// ForgetDelivery drops dir from the redelivery list and reports whether it
// was there.
func (st *State) ForgetDelivery(dir string) bool {
	kept := st.Deliveries[:0]
	for _, d := range st.Deliveries {
		if d.ConfigDir != dir {
			kept = append(kept, d)
		}
	}
	dropped := len(kept) != len(st.Deliveries)
	st.Deliveries = kept

	return dropped
}

func parseNumber(ref string) (int, bool) {
	if ref == "" || len(ref) > 6 {
		return 0, false
	}
	n := 0
	for _, r := range ref {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}

	return n, n > 0
}

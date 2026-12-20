package coordinator

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrDeliveryNotRecorded reports a switch that landed whose host delivery
// could not be recorded: the host holds the incoming badge, but redeliver does
// not know to refresh it. Re-running the same switch takes the already-active
// path, which records it.
var ErrDeliveryNotRecorded = errors.New("coordinator: switched, but the host delivery was not recorded")

// ErrHostLoginInUse refuses a switch that would move the host's own login --
// a full credential, refresh token included -- into the vault while a running
// Claude Code reads that directory. The session keeps renewing its copy of
// the single-use refresh token and writes it back (2026-12-01 probe,
// 3159d82); adopted, the vault would hold the same one, and whichever renews
// second loses the account. Nothing is written; closing those sessions, or
// waiting for them to end, is what unblocks it.
var ErrHostLoginInUse = errors.New("coordinator: a running Claude Code holds the folder's own login")

// Switched describes one switch.
type Switched struct {
	// Account is the account the target now holds.
	Account int
	// Adopted is the slot the target's own login was stored in, on the first
	// switch away from it.
	Adopted *int
	// Outgoing is the vault account whose badge the target held before.
	Outgoing *int
	// AlreadyActive is set when the target already held Account's current
	// access token: nothing was written to it.
	AlreadyActive bool
}

// Switch replaces the login at target with account ref's badge (ROADMAP 0.8).
// The order is the point (design.md): renew before any lock, so no network
// call stalls a live session; take Claude Code's three locks; re-read, archive
// the outgoing login, write both files, record the delivery; release.
//
// The delivery is recorded while the host locks are still held: two switches
// of the same host serialise on those locks, so the record lands in the order
// the writes did. Recorded after the release, a later switch could record
// first and be overwritten by an earlier one, and Redeliver would then switch
// the host back. The vault write takes no network and its own short lock.
func (k *Keyring) Switch(ctx context.Context, ref string, target platform.ClaudeTarget) (_ Switched, err error) {
	account, _, err := k.freshAccount(ctx, ref)
	if err != nil {
		return Switched{}, err
	}
	release, err := platform.AcquireAll(ctx, target.Locks())
	if err != nil {
		return Switched{}, err
	}
	defer func() { err = errors.Join(err, release()) }()

	switched, err := k.switchLocked(ctx, target, account)
	if err != nil {
		return Switched{}, err
	}
	// Recorded on the already-active path too, so a re-run repairs a record
	// that failed. RecordDelivery replaces what the directory held, which
	// drops the outgoing account's host delivery in the same write.
	if err := k.Store.Update(ctx, func(st *vault.State) error {
		st.RecordDelivery(target.ConfigDir, account.Number)

		return nil
	}); err != nil {
		// The vault error is carried as text, not wrapped: the host WAS
		// written, and a vault-lock timeout in the chain would read as
		// platform.ErrLockTimeout -- exit 3, "nothing happened".
		return switched, fmt.Errorf("coordinator: account %d: %w (%v)", account.Number, ErrDeliveryNotRecorded, err)
	}
	if !switched.AlreadyActive {
		k.emit(ctx, observability.EventSwitch, account.Number)
	}

	return switched, nil
}

// switchUnderLocks takes target's three locks, runs switchLocked and
// releases them -- deferred, so a panic cannot leave them behind -- joining a
// release error with the switch's own.
func (k *Keyring) switchUnderLocks(ctx context.Context, target platform.ClaudeTarget, account vault.Account) (_ Switched, err error) {
	release, err := platform.AcquireAll(ctx, target.Locks())
	if err != nil {
		return Switched{}, err
	}
	defer func() { err = errors.Join(err, release()) }()

	return k.switchLocked(ctx, target, account)
}

// redeliverHost rewrites the host's badge of account number through the switch
// sequence, the incoming account being the one already there: a renewal
// revoked the host's access token, and archiveOutgoing recognises that revoked
// badge by the delivery record, which is kept.
func (k *Keyring) redeliverHost(ctx context.Context, number int, target platform.ClaudeTarget) error {
	account, _, err := k.freshAccount(ctx, fmt.Sprint(number))
	if err != nil {
		return err
	}
	if _, err := k.switchUnderLocks(ctx, target, account); err != nil {
		return err
	}
	k.emit(ctx, observability.EventBadgeIssued, account.Number, slog.String("via", "redeliver-host"))

	return nil
}

// SwitchHeld runs steps 2-7 of a switch -- re-read, archive, merge, write --
// against target. The caller holds target.Locks(); Switch and Redeliver take
// them, and the live-session harness takes them itself so it drives the same
// code the CLI does.
func (k *Keyring) SwitchHeld(ctx context.Context, target platform.ClaudeTarget, incoming vault.Account) (Switched, error) {
	return k.switchLocked(ctx, target, incoming)
}

func (k *Keyring) switchLocked(ctx context.Context, target platform.ClaudeTarget, incoming vault.Account) (Switched, error) {
	// I-7, before anything else -- the vault included: a symlinked target is
	// the setup that destroys whatever it points at.
	for _, path := range []string{target.Credentials(), target.GlobalConfig} {
		if err := platform.RequireRegularOrAbsent(path); err != nil {
			return Switched{}, fmt.Errorf("coordinator: switching %s: %w", target.ConfigDir, err)
		}
	}

	// I-4: re-read under the locks. An unparseable file is refused, never
	// overwritten.
	live, err := readDocument(target.Credentials())
	if err != nil {
		return Switched{}, err
	}
	global, err := readDocument(target.GlobalConfig)
	if err != nil {
		return Switched{}, err
	}

	active, err := holdsCurrentToken(live, global, incoming)
	if err != nil {
		return Switched{}, fmt.Errorf("coordinator: account %d: %w", incoming.Number, err)
	}
	if active {
		return Switched{Account: incoming.Number, AlreadyActive: true}, nil
	}

	if err := k.refuseLiveHolders(live, target); err != nil {
		return Switched{}, err
	}

	archived, err := k.archive(ctx, target, live, global, incoming)
	if err != nil {
		return Switched{}, err
	}

	badge, err := credential.Badge(incoming.OAuth)
	if err != nil {
		return Switched{}, fmt.Errorf("coordinator: account %d: %w", incoming.Number, err)
	}
	if err := writeMerged(target.Credentials(), live, func(doc credential.Document) (credential.Document, error) {
		return credential.WithAccount(doc, badge)
	}); err != nil {
		return Switched{}, err
	}
	if k.betweenRenames != nil {
		k.betweenRenames()
	}
	if len(incoming.Identity) != 0 {
		if err := writeMerged(target.GlobalConfig, global, func(doc credential.Document) (credential.Document, error) {
			return credential.WithIdentity(doc, incoming.Identity)
		}); err != nil {
			return Switched{}, err
		}
	}

	return Switched{Account: incoming.Number, Adopted: archived.Adopted, Outgoing: archived.Outgoing}, nil
}

// refuseLiveHolders returns ErrHostLoginInUse, naming the PIDs, when target
// holds a full credential and a running Claude Code reads target. A badge --
// no refresh token -- is free to rewrite: the session re-reads it on its next
// turn and has no chain of its own to renew. Checked under the host locks,
// on the re-read file; a session starting after the check is the window left.
func (k *Keyring) refuseLiveHolders(live credential.Document, target platform.ClaudeTarget) error {
	if k.Sessions == nil {
		return nil
	}
	block, err := credential.Account(live)
	if err != nil {
		// No login, or one archiveOutgoing refuses on its own.
		return nil
	}
	tokens, err := credential.ReadTokens(block)
	if err != nil || tokens.RefreshToken == "" {
		return nil
	}
	var pids []string
	for _, s := range k.Sessions() {
		if filepath.Clean(s.ConfigDir) == filepath.Clean(target.ConfigDir) {
			pids = append(pids, fmt.Sprint(s.PID))
		}
	}
	if len(pids) == 0 {
		return nil
	}

	return fmt.Errorf("%w (%s, PID %s): close it first -- adopting its login would leave its refresh token in two places", ErrHostLoginInUse, target.ConfigDir, strings.Join(pids, ", "))
}

// archive runs archiveOutgoing and, when it changed the vault, persists that
// before the caller writes anything to the host. The decision is taken on a
// read first so a badge -- the common case -- costs no vault lock; a change is
// re-decided on the state read under the vault lock, so a concurrent kyomei
// write is never overwritten.
func (k *Keyring) archive(ctx context.Context, target platform.ClaudeTarget, live, global credential.Document, incoming vault.Account) (archiveResult, error) {
	state, err := k.Store.Read()
	if err != nil {
		return archiveResult{}, err
	}
	result, err := archiveOutgoing(state, target, live, global, incoming)
	if err != nil || !result.VaultChanged {
		return result, err
	}

	if err := k.Store.Update(ctx, func(st *vault.State) error {
		result, err = archiveOutgoing(st, target, live, global, incoming)

		return err
	}); err != nil {
		return archiveResult{}, fmt.Errorf("coordinator: storing the outgoing login of %s before switching: %w", target.ConfigDir, err)
	}

	return result, nil
}

// holdsCurrentToken answers whether target already holds incoming exactly as
// a switch would leave it: a badge -- no refresh token -- carrying incoming's
// current access token, compared in constant time, beside incoming's identity.
// A full credential with the same token is not "already active": its refresh
// token must still move into the vault, or two copies of a single-use token
// would quarantine each other. A stale identity -- a switch stopped between
// its two renames -- is not either, so the re-run writes it.
func holdsCurrentToken(live, global credential.Document, incoming vault.Account) (bool, error) {
	block, err := credential.Account(live)
	if errors.Is(err, credential.ErrNoAccount) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	onDisk, err := credential.ReadTokens(block)
	if err != nil || onDisk.RefreshToken != "" {
		// An unreadable live block is archiveOutgoing's to refuse.
		return false, nil
	}
	current, err := credential.ReadTokens(incoming.OAuth)
	if err != nil {
		return false, err
	}
	if subtle.ConstantTimeCompare([]byte(onDisk.AccessToken), []byte(current.AccessToken)) != 1 {
		return false, nil
	}
	if len(incoming.Identity) == 0 {
		return true, nil
	}
	want, err := credential.ReadIdentity(incoming.Identity)
	if err != nil {
		return false, err
	}
	have, _, err := liveIdentity(global)
	if err != nil {
		return false, nil
	}

	return have.AccountUUID == want.AccountUUID, nil
}

// writeMerged writes doc, as already read under the locks, with merge applied.
func writeMerged(path string, doc credential.Document, merge func(credential.Document) (credential.Document, error)) error {
	merged, err := merge(doc)
	if err != nil {
		return fmt.Errorf("coordinator: merging %s: %w", path, err)
	}
	encoded, err := credential.Encode(merged)
	if err != nil {
		return fmt.Errorf("coordinator: encoding %s: %w", path, err)
	}

	return platform.WriteFileAtomic(path, encoded, 0o600)
}

package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrAnotherCoordinator reports that something already answers as a kyomei
// coordinator at the address this one would serve: the zombie case of
// 02-architecture §4.2 step 4. The daemon exits 3 on it.
var ErrAnotherCoordinator = errors.New("coordinator: another coordinator already answers at this address; disable it before starting this one")

// GuardStartup asks the public address whether a coordinator already
// answers there. Anything that is not a kyomei /readyz -- the tunnel's own
// 502 while nothing listens, a timeout -- means the address is free. It is
// best-effort by design: an isolated zombie asks nobody, which is why the
// failover procedure disables the old coordinator first.
func (k *Keyring) GuardStartup(ctx context.Context, client *mesh.Client) error {
	ready, err := client.Ready(ctx)
	if err != nil || ready.Status == "" {
		return nil
	}
	if k.Events != nil {
		k.Events.Emit(ctx, observability.EventStartupGuardBlocked, slog.Uint64("epoch", ready.Epoch))
	}

	return fmt.Errorf("%w (it serves epoch %d)", ErrAnotherCoordinator, ready.Epoch)
}

// WriteMemberBadge writes a badge received from a coordinator into target,
// under Claude Code's three locks, merged key by key (I-1) and atomically
// (I-5). A target holding a login of its own -- a refresh token kyomei did not
// put there -- is refused rather than thrown away (I-4);
// ImportOwnThenWriteMemberBadge is the way to keep it.
func (k *Keyring) WriteMemberBadge(ctx context.Context, target platform.ClaudeTarget, oauth, identity json.RawMessage) error {
	_, err := k.writeMemberBadge(ctx, target, oauth, identity, false)

	return err
}

// ImportOwnThenWriteMemberBadge is WriteMemberBadge for a target that may
// hold a login of its own: that login is first stored in this machine's own
// vault, where kyomei renews it from then on, and only after the vault has it
// is the badge written (docs/TEAM-MEMBER-PROPOSAL.md §4). It answers the slot
// a login was stored in, or nil when there was none to keep.
//
// It works on the host's own Claude Code too, which `import` leaves alone:
// the rule that protects the host there -- never take a login a running
// session still holds, since its refresh token would then be in two places --
// is applied here instead (ErrHostLoginInUse). No delivery is recorded for
// target: it is the team's folder now, and this machine's own redelivery must
// not write it back.
func (k *Keyring) ImportOwnThenWriteMemberBadge(ctx context.Context, target platform.ClaudeTarget, oauth, identity json.RawMessage) (*int, error) {
	return k.writeMemberBadge(ctx, target, oauth, identity, true)
}

func (k *Keyring) writeMemberBadge(ctx context.Context, target platform.ClaudeTarget, oauth, identity json.RawMessage, importOwn bool) (*int, error) {
	tokens, err := credential.ReadTokens(oauth)
	if err != nil {
		return nil, err
	}
	if tokens.RefreshToken != "" {
		// A coordinator never sends one (I-2); a payload that has one is not
		// trusted to be a badge.
		return nil, errors.New("coordinator: a received badge carries a refresh token; refusing it")
	}
	if err := platform.EnsurePrivateDir(target.ConfigDir); err != nil {
		return nil, err
	}
	release, err := platform.AcquireAll(ctx, target.Locks())
	if err != nil {
		return nil, err
	}
	var adopted *int
	writeErr := func() error {
		live, err := readDocument(target.Credentials())
		if err != nil {
			return err
		}
		if ownLogin(live) {
			if !importOwn {
				return fmt.Errorf("%w: %s", ErrNotDelivered, target.ConfigDir)
			}
			if adopted, err = k.keepOwnLogin(ctx, target, live); err != nil {
				return err
			}
		}

		return writeBadge(target, vault.Account{OAuth: oauth, Identity: identity})
	}()

	return adopted, errors.Join(writeErr, release())
}

// ownLogin reports whether live holds a full credential: one with a refresh
// token, which only a login -- never a kyomei badge -- has.
func ownLogin(live credential.Document) bool {
	block, err := credential.Account(live)
	if err != nil {
		return false
	}
	current, err := credential.ReadTokens(block)

	return err == nil && current.RefreshToken != ""
}

// keepOwnLogin stores target's own login in the vault, under target's locks
// and before anything is written to it. It is the archive step of a switch,
// with the same two refusals: a symlinked file (I-7) and a running session.
func (k *Keyring) keepOwnLogin(ctx context.Context, target platform.ClaudeTarget, live credential.Document) (*int, error) {
	for _, path := range []string{target.Credentials(), target.GlobalConfig} {
		if err := platform.RequireRegularOrAbsent(path); err != nil {
			return nil, fmt.Errorf("coordinator: importing the login of %s: %w", target.ConfigDir, err)
		}
	}
	if err := k.refuseLiveHolders(live, target); err != nil {
		return nil, err
	}
	global, err := readDocument(target.GlobalConfig)
	if err != nil {
		return nil, err
	}
	archived, err := k.archive(ctx, target, live, global, vault.Account{})
	if err != nil {
		return nil, fmt.Errorf("coordinator: the login of %s was not stored, so the folder is left as it is: %w", target.ConfigDir, err)
	}

	return archived.Adopted, nil
}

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
// 02-arquitetura §4.2 step 4. The daemon exits 3 on it.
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
// (I-5). A member machine has no vault: the badge is the only credential it
// ever holds, and a target holding a login of its own -- a refresh token
// kyomei did not put there -- is refused rather than thrown away (I-4).
func (k *Keyring) WriteMemberBadge(ctx context.Context, target platform.ClaudeTarget, oauth, identity json.RawMessage) error {
	tokens, err := credential.ReadTokens(oauth)
	if err != nil {
		return err
	}
	if tokens.RefreshToken != "" {
		// A coordinator never sends one (I-2); a payload that has one is not
		// trusted to be a badge.
		return errors.New("coordinator: a received badge carries a refresh token; refusing it")
	}
	if err := platform.EnsurePrivateDir(target.ConfigDir); err != nil {
		return err
	}
	release, err := platform.AcquireAll(ctx, target.Locks())
	if err != nil {
		return err
	}
	writeErr := func() error {
		live, err := readDocument(target.Credentials())
		if err != nil {
			return err
		}
		if block, err := credential.Account(live); err == nil {
			if current, err := credential.ReadTokens(block); err == nil && current.RefreshToken != "" {
				return fmt.Errorf("%w: %s; log it out or pull into another --config-dir", ErrNotDelivered, target.ConfigDir)
			}
		}

		return writeBadge(target, vault.Account{OAuth: oauth, Identity: identity})
	}()

	return errors.Join(writeErr, release())
}

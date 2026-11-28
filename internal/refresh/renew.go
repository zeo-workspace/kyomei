package refresh

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrQuarantined reports an account whose refresh token was refused earlier.
// The CLI maps it to exit 3: blocked until a human logs in again.
var ErrQuarantined = errors.New("refresh: the account is quarantined; log in to it again with `kyomei add`")

// Renewal renews the accounts of one vault.
type Renewal struct {
	Store   *vault.Store
	Renewer Renewer
	Events  *observability.Emitter
	Now     func() time.Time
}

// EnsureFresh returns account ref with at least minLife left on its access
// token, renewing it when it has less.
//
// The compare-and-swap is I-11: the refresh token is snapshotted BEFORE the
// vault lock, and if another kyomei process replaced it while this one waited
// for the lock, the replacement is used and upstream is not called -- calling
// it with the consumed snapshot would answer invalid_grant and quarantine a
// healthy account. The rotated pair is persisted in the same locked update
// that obtained it (I-12), so no path renews without persisting.
func (r *Renewal) EnsureFresh(ctx context.Context, ref string, minLife time.Duration) (vault.Account, error) {
	state, err := r.Store.Read()
	if err != nil {
		return vault.Account{}, err
	}
	account, err := state.Resolve(ref)
	if err != nil {
		return vault.Account{}, err
	}
	if account.Quarantined {
		return vault.Account{}, fmt.Errorf("account %d: %w", account.Number, ErrQuarantined)
	}
	tokens, err := credential.ReadTokens(account.OAuth)
	if err != nil {
		return vault.Account{}, fmt.Errorf("account %d: %w", account.Number, err)
	}
	if r.remaining(tokens) >= minLife {
		return *account, nil
	}
	if tokens.RefreshToken == "" {
		return vault.Account{}, fmt.Errorf("account %d: %w", account.Number, credential.ErrNoRefreshToken)
	}

	snapshot := tokens.RefreshToken
	number := account.Number
	var result vault.Account
	var refused error

	err = r.Store.Update(ctx, func(st *vault.State) error {
		current, err := st.Resolve(fmt.Sprint(number))
		if err != nil {
			return err
		}
		live, err := credential.ReadTokens(current.OAuth)
		if err != nil {
			return err
		}
		if live.RefreshToken != snapshot {
			r.emit(ctx, observability.EventRenewSkippedCAS, number)
			result = *current

			return nil
		}

		grant, err := r.Renewer.Renew(ctx, snapshot)
		if errors.Is(err, ErrInvalidGrant) {
			current.Quarantined = true
			refused = err
			r.emit(ctx, observability.EventQuarantine, number)

			return nil
		}
		if err != nil {
			return fmt.Errorf("account %d: %w", number, err)
		}

		renewed, err := credential.WithTokens(current.OAuth, credential.Tokens{
			AccessToken:     grant.AccessToken,
			RefreshToken:    grant.RefreshToken,
			ExpiresAtMillis: grant.ExpiresAt.UnixMilli(),
		})
		if err != nil {
			return err
		}
		current.OAuth = renewed
		result = *current
		r.emit(ctx, observability.EventRenew, number, slog.String("outcome", "rotated"))

		return nil
	})
	if err != nil {
		return vault.Account{}, err
	}
	if refused != nil {
		return vault.Account{}, fmt.Errorf("account %d: %w: %w", number, ErrQuarantined, refused)
	}

	return result, nil
}

// Remaining is how long the access token in block still lives.
func (r *Renewal) Remaining(block []byte) (time.Duration, error) {
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		return 0, err
	}

	return r.remaining(tokens), nil
}

func (r *Renewal) remaining(tokens credential.Tokens) time.Duration {
	return time.UnixMilli(tokens.ExpiresAtMillis).Sub(r.Now())
}

func (r *Renewal) emit(ctx context.Context, event observability.Event, account int, attrs ...slog.Attr) {
	if r.Events == nil {
		return
	}
	r.Events.Emit(ctx, event, append([]slog.Attr{slog.Int("account", account)}, attrs...)...)
}

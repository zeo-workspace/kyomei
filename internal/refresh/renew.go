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

// FailedRenewal is a renewal of one account that did not happen: refused for
// good (it then also matches ErrQuarantined) or failed for a reason that may
// pass. It names the account so the CLI can tell the operator which one, and
// carries the failure's code, never a token or a response body.
type FailedRenewal struct {
	Account int
	Code    string
	Err     error
}

func (e *FailedRenewal) Error() string { return fmt.Sprintf("account %d: %v", e.Account, e.Err) }

func (e *FailedRenewal) Unwrap() error { return e.Err }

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
	if account.ExportedAt != nil {
		// Before the token is even read: its refresh token belongs to
		// another vault now, and even a still-fresh access token is not
		// handed out -- deliveries of it were dropped with the export.
		return vault.Account{}, fmt.Errorf("account %d: %w", account.Number, vault.ErrExported)
	}
	if account.Quarantined {
		code := account.LastRenewError
		if code == "" {
			code = "quarantined"
		}

		return vault.Account{}, &FailedRenewal{Account: account.Number, Code: code, Err: ErrQuarantined}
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
	var failed *FailedRenewal

	err = r.Store.Update(ctx, func(st *vault.State) error {
		current, err := st.Resolve(fmt.Sprint(number))
		if err != nil {
			return err
		}
		if current.ExportedAt != nil {
			// Exported while this process waited for the lock: the
			// snapshot is the token the other vault now holds.
			return fmt.Errorf("account %d: %w", number, vault.ErrExported)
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
		if err != nil && ctx.Err() != nil {
			// Interrupted here, not refused upstream: nothing to record.
			return fmt.Errorf("account %d: %w", number, err)
		}
		if err != nil {
			// Persisted, not returned: the failure is recorded under the
			// same lock, and the tokens are left exactly as they were.
			now := r.Now().UTC()
			code := FailureCode(err)
			current.LastRenewError = code
			current.ConsecutiveFailures++
			failed = &FailedRenewal{Account: number, Code: code, Err: err}
			if errors.Is(err, ErrInvalidGrant) {
				// A new quarantine is news even to an operator told about a
				// flaky network an hour ago: the notice clock restarts.
				current.Quarantined = true
				current.QuarantinedAt = &now
				current.NotifiedAt = nil
				failed.Err = fmt.Errorf("%w: %w", ErrQuarantined, err)
				r.emit(ctx, observability.EventQuarantine, number, slog.String("code", code))

				return nil
			}
			r.emit(ctx, observability.EventRenewFailed, number,
				slog.String("code", code), slog.Int("consecutiveFailures", current.ConsecutiveFailures))

			return nil
		}

		renewed, err := credential.WithTokens(current.OAuth, credential.Tokens{
			AccessToken:     grant.AccessToken,
			RefreshToken:    grant.RefreshToken,
			ExpiresAtMillis: grant.ExpiresAt.UnixMilli(),
		})
		if err != nil {
			return err
		}
		if !grant.LoginExpiresAt.IsZero() {
			if renewed, err = credential.WithLoginExpiry(renewed, grant.LoginExpiresAt.UnixMilli()); err != nil {
				return err
			}
		}
		now := r.Now().UTC()
		current.OAuth = renewed
		current.LastRenewedAt = &now
		current.LastRenewError = ""
		current.ConsecutiveFailures = 0
		result = *current
		r.emit(ctx, observability.EventRenew, number, slog.String("outcome", "rotated"), slog.Bool("loginExpiryGiven", !grant.LoginExpiresAt.IsZero()))

		return nil
	})
	if err != nil {
		return vault.Account{}, err
	}
	if failed != nil {
		return vault.Account{}, failed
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

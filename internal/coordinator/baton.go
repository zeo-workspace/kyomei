package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The renewal baton (docs/TEAM-MEMBER-PROPOSAL.md §10.1). A refresh token is
// single-use, so exactly one process may renew at a time: the holder of the
// baton, a lease with an expiry and an epoch. The holder refreshes it on every
// renewal check; a holder that cannot refresh it stops renewing BEFORE the
// lease ends -- that ordering, not anyone noticing, is what keeps two renewers
// from overlapping. Taking a free baton advances the epoch, and every member
// refuses a lower one.
//
// With one machine holding the refresh tokens this is the coordinator there
// has been since 0.4.0, written down: the baton lives in that machine's vault
// and has one possible holder. It is an interface because the next step puts
// it somewhere several machines can reach.

// DefaultLease is how long a baton is held without being refreshed.
const DefaultLease = 2 * time.Minute

// ErrBatonHeld reports a baton another holder has, with lease left.
var ErrBatonHeld = errors.New("coordinator: another coordinator holds the renewal baton")

// ErrBatonLost reports a lease that is no longer this holder's: another one
// took the baton after it ran out. Only a restart, once that holder's lease
// ends in turn, makes this process a coordinator again.
var ErrBatonLost = errors.New("coordinator: the renewal baton was taken by another coordinator")

// Lease is a baton as its holder has it.
type Lease struct {
	Holder    string
	Epoch     uint64
	ExpiresAt time.Time
	// Versions, from a take, are the renewals announced to the arbiter.
	Versions []AnnouncedVersion
	// ArbiterID is what the arbiter that gave it calls itself.
	ArbiterID string
}

// Baton is where the lease lives.
type Baton interface {
	// Take takes a baton that is free, expired, or already holder's, and
	// advances the epoch. ErrBatonHeld when another holder has lease left.
	Take(ctx context.Context, holder string, ttl time.Duration, now time.Time) (Lease, error)
	// Refresh extends lease. ErrBatonLost when it is no longer this holder's.
	Refresh(ctx context.Context, lease Lease, ttl time.Duration, now time.Time) (Lease, error)
	// Release gives the baton back, so the next holder need not wait.
	Release(ctx context.Context, lease Lease) error
}

// VaultBaton keeps the baton in this machine's vault, beside the epoch it
// advances.
type VaultBaton struct {
	Store *vault.Store
}

// Take implements Baton.
func (b *VaultBaton) Take(ctx context.Context, holder string, ttl time.Duration, now time.Time) (Lease, error) {
	var lease Lease
	err := b.Store.Update(ctx, func(st *vault.State) error {
		if held := st.Baton; held != nil && held.Holder != holder && now.Before(held.ExpiresAt) {
			return fmt.Errorf("%w (%s, until %s)", ErrBatonHeld, held.Holder, held.ExpiresAt.UTC().Format(time.RFC3339))
		}
		st.Epoch++
		st.Baton = &vault.Baton{Holder: holder, ExpiresAt: now.Add(ttl).UTC()}
		lease = Lease{Holder: holder, Epoch: st.Epoch, ExpiresAt: st.Baton.ExpiresAt}

		return nil
	})

	return lease, err
}

// Refresh implements Baton.
func (b *VaultBaton) Refresh(ctx context.Context, lease Lease, ttl time.Duration, now time.Time) (Lease, error) {
	err := b.Store.Update(ctx, func(st *vault.State) error {
		// An expired lease nobody else took is still this holder's to extend.
		if st.Baton == nil || st.Baton.Holder != lease.Holder || st.Epoch != lease.Epoch {
			return ErrBatonLost
		}
		st.Baton.ExpiresAt = now.Add(ttl).UTC()
		lease.ExpiresAt = st.Baton.ExpiresAt

		return nil
	})

	return lease, err
}

// Release implements Baton.
func (b *VaultBaton) Release(ctx context.Context, lease Lease) error {
	return b.Store.Update(ctx, func(st *vault.State) error {
		if st.Baton != nil && st.Baton.Holder == lease.Holder && st.Epoch == lease.Epoch {
			st.Baton = nil
		}

		return nil
	})
}

func (s *Server) leaseFor() time.Duration {
	if s.LeaseFor > 0 {
		return s.LeaseFor
	}

	return DefaultLease
}

// mayRenew answers whether this process may renew a token now: it holds a
// lease with more than the margin left. The margin is the time a renewal
// started now may take to land -- a quarter of the lease, 30 s at most -- so
// that nothing this holder began is still running when the lease ends.
func (s *Server) mayRenew(now time.Time) bool {
	lease := s.lease.Load()
	if lease == nil {
		return false
	}

	return now.Before(lease.ExpiresAt.Add(-min(30*time.Second, s.leaseFor()/4)))
}

// refreshBaton extends the lease on each renewal check. A refresh that fails
// leaves the lease as it was, running out; one that finds the baton gone ends
// this process's time as coordinator.
func (s *Server) refreshBaton(ctx context.Context, now time.Time) {
	lease := s.lease.Load()
	if lease == nil {
		return
	}
	fresh, err := s.Baton.Refresh(ctx, *lease, s.leaseFor(), now)
	note := ""
	switch {
	case errors.Is(err, ErrBatonLost):
		s.lease.CompareAndSwap(lease, nil)
		if err := s.dropMirror(ctx); err != nil {
			s.Log.WarnContext(ctx, "recording the lost baton", slog.String("error", err.Error()))
		}
		s.lostOnce.Do(func() { close(s.lost) })
		s.Log.ErrorContext(ctx, "the renewal baton was taken by another coordinator: this one renews nothing more", slog.Uint64("epoch", lease.Epoch))

		return
	case err != nil:
		note = err.Error()
	default:
		// Handed back while the arbiter was being asked: it stays handed back.
		if s.lease.CompareAndSwap(lease, &fresh) {
			err = s.mirrorLease(ctx, fresh)
		}
		if err != nil {
			note = err.Error()
		}
	}
	if note != "" && note != s.batonNote {
		s.Log.WarnContext(ctx, "the renewal baton was not refreshed; renewing stops before the lease ends",
			slog.Time("leaseEnds", lease.ExpiresAt), slog.String("error", note))
	}
	s.batonNote = note
}

// Lost is closed when this process finds the baton taken by another
// coordinator. kyomeid exits on it.
func (s *Server) Lost() <-chan struct{} { return s.lost }

// ReleaseBaton gives the baton back at a clean stop.
func (s *Server) ReleaseBaton(ctx context.Context) error {
	lease := s.lease.Swap(nil)
	if lease == nil || s.Baton == nil {
		return nil
	}
	// The vault first: nothing here may renew once the arbiter lets go.
	return errors.Join(s.dropMirror(ctx), s.Baton.Release(ctx, *lease))
}

// storedAccount answers account ref as the vault holds it, with no renewal,
// and the time its access token has left: what a coordinator without the
// baton may still hand out.
func (k *Keyring) storedAccount(ref string) (vault.Account, time.Duration, error) {
	state, err := k.Store.Read()
	if err != nil {
		return vault.Account{}, 0, err
	}
	account, err := state.Resolve(ref)
	if err != nil {
		return vault.Account{}, 0, err
	}
	switch {
	case account.ExportedAt != nil:
		return vault.Account{}, 0, vault.ErrExported
	case account.Quarantined:
		return vault.Account{}, 0, refresh.ErrQuarantined
	case account.Copy.IsBehind():
		return vault.Account{}, 0, refresh.ErrCopyBehind
	}
	left, err := k.Renewal.Remaining(account.OAuth)

	return *account, left, err
}

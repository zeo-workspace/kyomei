package coordinator

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A lease the arbiter gave is written in this machine's vault too, where every
// other kyomei process of the machine finds it: the redelivery timer and the
// commands renew accounts as well, and none of them asks the arbiter for the
// baton (renewal_gate.go).

// ErrNeedsArbiter reports a coordinator started without its arbiter while a
// member holds a copy of its accounts, or held one that no renewal ended yet.
var ErrNeedsArbiter = errors.New("coordinator: a successor has a copy of an account's login, or had one that is not ended yet, so two machines could renew it; start kyomeid with --arbiter, which ends the copies of a successor that was removed. Only if the arbiter is gone for good: `kyomei team successor --remove --force`, which takes every copy back without it")

func (s *Server) needsArbiter() error {
	if _, remote := s.Baton.(*ArbiterBaton); remote {
		return nil
	}
	state, err := s.Keyring.Store.Read()
	if err != nil {
		return err
	}
	if state.HasSuccessors() || state.Standby != nil || len(state.OpenCopies()) > 0 {
		return ErrNeedsArbiter
	}

	return nil
}

// ErrOtherArbiter reports an arbiter that did not number the copies that are
// out: a new one, or the same after losing its memory. What it does not know, a
// successor may have done.
var ErrOtherArbiter = errors.New("coordinator: this is not the arbiter that knows of the logins the successors have, or it lost its memory, so nobody can say whether one of them renewed since. Go back to that arbiter; if it is gone for good, run `kyomei team successor --remove --force` on the coordinator, start it again, and name the successors anew")

// recordTake writes the baton just taken from the arbiter into st, and what
// the arbiter said of each account.
func (s *Server) recordTake(ctx context.Context, st *vault.State, lease Lease) error {
	arbiter, remote := s.Baton.(*ArbiterBaton)
	if !remote {
		// needsArbiter let it start: no copy is out.
		st.LeaveArbiter()

		return nil
	}
	copies := st.Standby != nil || st.HasSuccessors() || len(st.OpenCopies()) > 0
	if copies && st.ArbiterID != "" && st.ArbiterID != lease.ArbiterID {
		return ErrOtherArbiter
	}
	st.Arbiter, st.ArbiterID = arbiter.URL, lease.ArbiterID
	st.Baton = &vault.Baton{Holder: s.Holder, ExpiresAt: lease.ExpiresAt, Epoch: lease.Epoch}
	for i := range st.Accounts {
		s.compareVersion(ctx, &st.Accounts[i], lease.Versions)
	}

	return nil
}

// compareVersion settles what the login of account is by the arbiter's word:
// one that another machine renewed since is not used here until its new login
// arrives. Nothing the arbiter says makes an old copy good again, and an account
// whose last successor is gone stays open until a renewal was announced: that
// successor may be asleep with a copy the arbiter still calls current.
func (s *Server) compareVersion(ctx context.Context, account *vault.Account, versions []AnnouncedVersion) {
	held := &account.Copy
	defer func() { held.Restored = false }()
	if held.Alone() || held.Fresh {
		return
	}
	id := account.CopyID()
	for _, last := range versions {
		switch {
		case last.Account != id || last.Version <= max(held.Version, held.Behind):
		case last.Mine && !held.Restored && !held.IsBehind():
			// Announced here, and this process stopped before it recorded the
			// outcome. The login here is all there is of that version.
			held.Version = last.Version
		default:
			held.Behind = last.Version
			s.successionEvent(ctx, "behind", slog.Int("account", account.Number))
		}
	}
}

// compareRestored does the same for logins that came out of a backup while this
// process had the baton.
func (s *Server) compareRestored(ctx context.Context, state *vault.State) {
	arbiter, remote := s.Baton.(*ArbiterBaton)
	restored := func(a vault.Account) bool { return a.Copy.Restored }
	if !remote || !slices.ContainsFunc(state.Accounts, restored) {
		return
	}
	roster, err := arbiter.Roster(ctx)
	if err == nil {
		err = s.Keyring.Store.Update(ctx, func(st *vault.State) error {
			if st.ArbiterID != "" && st.ArbiterID != roster.Arbiter {
				return ErrOtherArbiter
			}
			for i := range st.Accounts {
				if restored(st.Accounts[i]) {
					s.compareVersion(ctx, &st.Accounts[i], roster.Versions)
				}
			}

			return nil
		})
	}
	if err != nil {
		s.Log.WarnContext(ctx, "comparing the logins of a backup with the arbiter; tried again at the next check", slog.String("error", err.Error()))
	}
}

// endOpenCopies renews the accounts a former successor may still have a copy
// of, once: announcing the renewal is what ends that copy.
func (s *Server) endOpenCopies(ctx context.Context, state *vault.State) {
	if _, remote := s.Baton.(*ArbiterBaton); !remote || state.Standby != nil {
		return
	}
	for _, number := range state.OpenCopies() {
		// A failure left its own event, and the next check tries again.
		if _, err := s.Keyring.Renewal.EnsureFresh(ctx, fmt.Sprint(number), endsEveryBadge); err != nil {
			continue
		}
		if _, err := s.Keyring.redeliverAccount(ctx, number, ""); err != nil {
			s.Log.WarnContext(ctx, "rewriting the badges of an account a successor had", slog.Int("account", number), slog.String("error", err.Error()))
		}
	}
}

// endsEveryBadge is longer than any access token lives, so asking for that much
// time left renews.
const endsEveryBadge = 24 * time.Hour

// mirrorLease keeps the vault's note of the lease current. A note that is gone
// was taken back (handback) and is not written again.
func (s *Server) mirrorLease(ctx context.Context, lease Lease) error {
	arbiter, remote := s.Baton.(*ArbiterBaton)
	if !remote {
		return nil
	}

	return s.Keyring.Store.Update(ctx, func(st *vault.State) error {
		if st.Baton != nil && st.Baton.Holder == s.Holder {
			st.Baton.ExpiresAt, st.Arbiter, st.ArbiterID = lease.ExpiresAt, arbiter.URL, lease.ArbiterID
		}

		return nil
	})
}

func (s *Server) dropMirror(ctx context.Context) error {
	if _, remote := s.Baton.(*ArbiterBaton); !remote {
		return nil
	}

	return s.Keyring.Store.Update(ctx, func(st *vault.State) error {
		if st.Baton != nil && st.Baton.Holder == s.Holder {
			st.Baton = nil
		}

		return nil
	})
}

// SuccessorKeys are the keys the successors sign with.
func SuccessorKeys(st *vault.State) []ed25519.PublicKey {
	var keys []ed25519.PublicKey
	for _, m := range st.Members {
		if len(m.Successor) > 0 {
			keys = append(keys, m.SignPub)
		}
	}

	return keys
}

// NamedSuccessors is who the arbiter must let take the baton, and for what.
func NamedSuccessors(st *vault.State) []NamedSuccessor {
	var named []NamedSuccessor
	for _, m := range st.Members {
		if len(m.Successor) == 0 {
			continue
		}
		one := NamedSuccessor{Key: base64.RawURLEncoding.EncodeToString(m.SignPub), Accounts: []string{}}
		for _, n := range m.Successor {
			if account, err := st.Resolve(fmt.Sprint(n)); err == nil && account.CopyID() != "" {
				one.Accounts = append(one.Accounts, account.CopyID())
			}
		}
		named = append(named, one)
	}

	return named
}

// nameSuccessors tells the arbiter who the successors are, whenever that
// changed. The machine holding the baton has the vault that decides it.
func (s *Server) nameSuccessors(ctx context.Context, state *vault.State) {
	arbiter, remote := s.Baton.(*ArbiterBaton)
	if !remote || state.Standby != nil {
		return
	}
	named := NamedSuccessors(state)
	set := fmt.Sprint(named)
	if s.named != nil && *s.named == set {
		return
	}
	if err := arbiter.SetSuccessors(ctx, named); err != nil {
		s.Log.WarnContext(ctx, "naming the successors to the arbiter; asked again at the next check", slog.String("error", err.Error()))

		return
	}
	s.named = &set
}

// AccountsAttr names accounts in an event. As text: the redactor lets no value
// through whose kind it cannot look into, a list included.
func AccountsAttr(numbers []int) slog.Attr {
	return slog.String("accounts", strings.Trim(fmt.Sprint(numbers), "[]"))
}

// successionEvent leaves one line about a copy or the baton changing hands.
func (s *Server) successionEvent(ctx context.Context, outcome string, attrs ...slog.Attr) {
	s.event(ctx, observability.EventSuccession, append([]slog.Attr{slog.String("outcome", outcome)}, attrs...)...)
}

package coordinator

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Succession, the server's side (docs/TEAM-MEMBER-PROPOSAL.md §10.7). The
// machine holding the baton gives each successor its copy, takes back what
// one renewed, and gives the baton back when the coordinator asks. The same
// handlers run on the coordinator and on a successor standing in for it.

// standingBy answers for a machine that does not hold the baton: a successor
// that waits serves nobody, and neither it nor a coordinator that lost the
// baton gives out copies.
func (s *Server) standingBy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		standby, path := s.AnswerKey != nil, r.URL.Path
		copies := path == mesh.PathSuccession || path == mesh.PathHandback
		switch {
		case path == mesh.PathProbe || !strings.HasPrefix(path, "/v1/"):
		case standby && (path == mesh.PathJoin || path == mesh.PathReport):
			writeError(w, http.StatusServiceUnavailable, mesh.CodeStandingBy, "a successor is standing in for the coordinator: ask again when that one is back")

			return
		case (standby || copies) && s.lease.Load() == nil:
			writeError(w, http.StatusServiceUnavailable, mesh.CodeStandingBy, "this machine does not hold the renewal baton")

			return
		}
		next.ServeHTTP(w, r)
	})
}

// showDelegation puts the coordinator's word on a successor's answer.
func (s *Server) showDelegation(h http.Header) {
	if s.AnswerKey == nil {
		return
	}
	if state, err := s.Keyring.Store.Read(); err == nil && state.Standby != nil {
		var d mesh.Delegation
		if json.Unmarshal(state.Standby.Delegation, &d) == nil {
			mesh.SetDelegation(h, d)
		}
	}
}

func (s *Server) probe(w http.ResponseWriter, _ *http.Request) {
	writeWire(w, http.StatusOK, mesh.ProbeResponse{Holding: s.lease.Load() != nil})
}

// successor is authenticate for the members that hold copies.
func (s *Server) successor(w http.ResponseWriter, r *http.Request) (vault.Member, bool) {
	member, ok := s.authenticate(w, r)
	if ok && len(member.Successor) == 0 && s.AnswerKey != nil {
		// Only the coordinator says who is a successor: the sender may be one
		// for accounts this machine has nothing to do with.
		s.notServed(w)

		return vault.Member{}, false
	}
	if ok && len(member.Successor) == 0 {
		if state, err := s.Keyring.Store.Read(); err != nil || state.AwaitsLogin() {
			awaitingLogin(w)

			return vault.Member{}, false
		}
		writeError(w, http.StatusForbidden, mesh.CodeNotSuccessor, "this member is not a successor")

		return vault.Member{}, false
	}

	return member, ok
}

// notServed is a successor's answer to a member it does not know: the
// coordinator may, so it is no refusal.
func (s *Server) notServed(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, mesh.CodeStandingBy, "a successor is standing in for the coordinator and does not serve this member: ask again when the coordinator is back")
}

// awaitingLogin is a coordinator's answer to a machine that is no successor by a
// vault that may be older than its naming (vault.State.AwaitsLogin): told that
// it is none, the machine would delete the only login that works.
func awaitingLogin(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, mesh.CodeCopyBehind, "this machine waits for a newer login of an account and takes no copy away until it has one: name the successor again, or log in again")
}

// succession answers a successor its copy: its accounts with their refresh
// tokens, each under the version the arbiter knows it by.
func (s *Server) succession(w http.ResponseWriter, r *http.Request) {
	member, ok := s.successor(w, r)
	if !ok {
		return
	}
	ctx, now := r.Context(), s.Now().UTC()
	resp := mesh.SuccessionResponse{Epoch: s.epoch.Load()}
	copied := mesh.SuccessionCopy{Epoch: resp.Epoch, SentAt: now}
	err := s.Keyring.Store.Update(ctx, func(st *vault.State) error {
		current := st.FindMember(member.ID)
		if current == nil {
			return mesh.ErrUnknownMember
		}
		for _, number := range current.Successor {
			account, err := st.Resolve(fmt.Sprint(number))
			if err != nil {
				return err
			}
			if err := s.version(ctx, st, account); err != nil {
				return fmt.Errorf("account %d: %w", number, err)
			}
			copied.Accounts = append(copied.Accounts, copyOf(*account))
		}
		copied.Members = membersFor(st, current.Successor)
		copied.ArbiterID, copied.Unsettled = st.ArbiterID, st.AwaitsLogin()
		key, err := st.EnsureCopyKey()
		if err != nil {
			return err
		}
		resp.OfferKey = key.PublicKey().Bytes()
		if s.AnswerKey == nil {
			own, err := st.EnsureCoordinatorKey()
			if err != nil {
				return err
			}
			copied.Leader = mesh.LeaderKeys{SignPub: mesh.PublicOf(own), EncPub: resp.OfferKey}
			delegation := mesh.Delegate(own, current.SignPub, now.Add(mesh.DelegationLife))
			copied.Delegation = &delegation
		}
		current.LastCopyAt, current.LastSeenAt = &now, &now
		resp.Version = badgeVersion(st, *current, resp.Epoch)

		return nil
	})
	if errors.Is(err, errNotCompared) {
		awaitingLogin(w)

		return
	}
	if err != nil {
		s.internal(w, r, err)

		return
	}
	if resp.Sealed, err = mesh.SealSuccession(member.EncPub, member.ID, copied); err != nil {
		s.internal(w, r, err)

		return
	}
	writeWire(w, http.StatusOK, resp)
}

// version gives an account that has none yet the one its copy travels under: a
// login the arbiter never heard of -- the first copy of it, or a new login --
// is announced as it is, without being renewed. One that turns out to be old is
// sent all the same, marked: the successor that has the newer one gives it.
func (s *Server) version(ctx context.Context, st *vault.State, account *vault.Account) error {
	held := account.Copy
	if held.IsBehind() || (held.Version > 0 && !held.Fresh && !held.Restored) {
		return nil
	}
	if s.Keyring.Renewal.Gate == nil {
		return ErrNeedsArbiter
	}
	// Detached, as a renewal is: a version announced and not recorded would
	// make every other copy an old one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Keyring.Renewal.Gate(ctx, st, account); err != nil && !account.Copy.IsBehind() {
		return err
	}

	return nil
}

func copyOf(a vault.Account) mesh.AccountCopy {
	return mesh.AccountCopy{
		Number: a.Number, Version: a.Copy.Version, Alias: a.Alias, Email: a.Email, AccountUUID: a.AccountUUID,
		OAuth: a.OAuth, Identity: a.Identity, Quarantined: a.Quarantined, Behind: a.Copy.IsBehind(), LastRenewedAt: a.LastRenewedAt,
	}
}

// membersFor are the members a successor will serve, each with only those of
// its accounts the successor can renew.
func membersFor(st *vault.State, accounts []int) []mesh.MemberCopy {
	var members []mesh.MemberCopy
	theirs := func(all []int) []int {
		return slices.DeleteFunc(slices.Clone(all), func(n int) bool { return !slices.Contains(accounts, n) })
	}
	for _, m := range st.Members {
		if served := theirs(m.Accounts); !m.Pending && len(served) > 0 {
			members = append(members, mesh.MemberCopy{
				ID: m.ID, Name: m.Name, Code: m.Code, SignPub: m.SignPub, EncPub: m.EncPub,
				Accounts: served, Successor: theirs(m.Successor), Person: m.Person,
			})
		}
	}

	return members
}

// offer takes the accounts a successor renewed while it stood in, and only
// those this machine was told it is behind on: the version has to be the one
// the arbiter named.
func (s *Server) offer(w http.ResponseWriter, r *http.Request) {
	member, ok := s.successor(w, r)
	if !ok {
		return
	}
	var req mesh.SuccessionOffer
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the body is not an offer")

		return
	}
	state, err := s.Keyring.Store.Read()
	if err != nil {
		s.internal(w, r, err)

		return
	}
	key, err := state.EnsureCopyKey()
	if err != nil {
		s.internal(w, r, err)

		return
	}
	copied, err := mesh.OpenOffer(key, member.ID, req.Sealed)
	if err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the offer does not open with this machine's key")

		return
	}
	taken, err := s.takeCopies(r.Context(), copied.Accounts, func(_ *vault.State, own vault.Account, c mesh.AccountCopy) bool {
		return slices.Contains(member.Successor, own.Number) && own.Copy.IsBehind() && own.Copy.Behind == c.Version && !c.Behind
	})
	if err != nil {
		s.internal(w, r, err)

		return
	}
	if len(taken) > 0 {
		s.successionEvent(r.Context(), "copy-taken", slog.String("member", member.Name), AccountsAttr(taken))
	}
	writeWire(w, http.StatusOK, mesh.SuccessionTaken{Taken: len(taken)})
}

// takeCopies stores the copies that wanted lets in, matched by account id, and
// rewrites the badges this machine had delivered of them: the renewal that made
// a newer copy revoked those.
func (s *Server) takeCopies(ctx context.Context, copies []mesh.AccountCopy, wanted func(st *vault.State, own vault.Account, c mesh.AccountCopy) bool) ([]int, error) {
	var taken []int
	err := s.Keyring.Store.Update(ctx, func(st *vault.State) error {
		taken = nil
		for _, c := range copies {
			own := accountByUUIDIn(st, c.AccountUUID)
			if own == nil || !wanted(st, *own, c) {
				continue
			}
			applyCopy(own, c)
			taken = append(taken, own.Number)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, number := range taken {
		if _, err := s.Keyring.redeliverAccount(ctx, number, ""); err != nil {
			s.Log.WarnContext(ctx, "rewriting the badges of an account a successor renewed", slog.Int("account", number), slog.String("error", err.Error()))
		}
	}

	return taken, nil
}

// applyCopy replaces own's login with c's. The name and the number stay.
func applyCopy(own *vault.Account, c mesh.AccountCopy) {
	own.OAuth = c.OAuth
	if len(c.Identity) > 0 {
		own.Identity = c.Identity
	}
	own.Copy = vault.CopyState{Version: c.Version}
	if c.Behind {
		// Which version is the current one is not said, only that it is later.
		own.Copy.Behind = c.Version + 1
	}
	own.LastRenewedAt = c.LastRenewedAt
	own.LastRenewError, own.ConsecutiveFailures, own.NotifiedAt = "", 0, nil
	if own.Quarantined = c.Quarantined; !own.Quarantined {
		own.QuarantinedAt = nil
	}
}

// errKeepsCopies stops a handback whose sender does not have every copy yet.
var errKeepsCopies = errors.New("coordinator: a copy here is newer than the one the coordinator has")

// handback ends this machine's time as coordinator, at the request of the one
// it stands in for and only once that one has every login renewed here: the
// check and the end are one write of the vault, which each renewal waits for.
func (s *Server) handback(w http.ResponseWriter, r *http.Request) {
	member, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if member.ID != mesh.LeaderID || s.AnswerKey == nil {
		writeError(w, http.StatusForbidden, mesh.CodeNotSuccessor, "only the coordinator asks for the baton back")

		return
	}
	var req mesh.HandbackRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the body is not a handback request")

		return
	}
	err := s.Keyring.Store.Update(r.Context(), func(st *vault.State) error {
		// Not for an account that a coordinator restored from a backup did not
		// name (dropUnnamed): it cannot fetch that one, and it is kept here.
		for _, a := range st.Accounts {
			if slices.Contains(member.Successor, a.Number) && a.Copy.Version > req.Versions[a.CopyID()] {
				return errKeepsCopies
			}
		}
		st.Baton = nil

		return nil
	})
	if errors.Is(err, errKeepsCopies) {
		writeError(w, http.StatusConflict, mesh.CodeCopyBehind, "an account was renewed here since: fetch the copies again")

		return
	}
	if err != nil {
		s.internal(w, r, err)

		return
	}
	lease := s.lease.Swap(nil)
	if lease != nil {
		// Detached: the answer must not decide whether the baton is freed.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		if err := s.Baton.Release(ctx, *lease); err != nil {
			// It frees itself when the lease ends; nothing renews here until then.
			s.Log.WarnContext(ctx, "giving the baton back", slog.String("error", err.Error()))
		}
	}
	s.successionEvent(r.Context(), "gave-back")
	writeWire(w, http.StatusOK, struct{}{})
}

// TakeRoleBack is TakeRole for a coordinator that may find one of its
// successors in its place: it takes the baton back from it, however many tries
// that needs. Only with no successor, or with the baton held by a machine that
// is not one of them, does it answer ErrBatonHeld.
func (s *Server) TakeRoleBack(ctx context.Context, client *mesh.Client, every time.Duration) (uint64, error) {
	note, named := "", false
	for {
		epoch, err := s.TakeRole(ctx)
		if !errors.Is(err, ErrBatonHeld) {
			return epoch, err
		}
		state, readErr := s.Keyring.Store.Read()
		if readErr != nil {
			return 0, readErr
		}
		if !named && !slices.ContainsFunc(state.Accounts, func(a vault.Account) bool { return a.Copy.Restored }) {
			// A successor removed while the arbiter did not answer still counts
			// as one there; told who is left, it lets go of the baton. Not from
			// a restored vault, which may be older than the naming.
			named = true
			s.nameSuccessors(ctx, state)

			continue
		}
		if !state.HasSuccessors() {
			return 0, err
		}
		reclaimed := s.Reclaim(ctx, client)
		switch {
		case reclaimed == nil:
			continue
		case errors.Is(reclaimed, mesh.ErrNotTheCoordinator):
			return 0, fmt.Errorf("%w; it is not one of this vault's successors", err)
		case errors.Is(reclaimed, ErrOtherArbiter):
			return 0, reclaimed
		case reclaimed.Error() != note:
			note = reclaimed.Error()
			s.Log.WarnContext(ctx, "a successor holds the renewal baton and has not given it back yet; asking again", slog.String("error", note), slog.Duration("every", every))
		}
		if !sleepFor(ctx, every) {
			return 0, ctx.Err()
		}
	}
}

// Reclaim is the coordinator back from an absence, finding a successor in its
// place: it fetches the logins renewed meanwhile, stores them, and only then
// asks for the baton. The next TakeRole finds it free. Who answers is told by
// this vault's list of successors, and each gives back only what it was given.
func (s *Server) Reclaim(ctx context.Context, client *mesh.Client) error {
	var own mesh.MemberKeys
	client.Successors = []ed25519.PublicKey{}
	if err := s.Keyring.Store.Update(ctx, func(st *vault.State) (err error) {
		client.Successors = append(client.Successors, SuccessorKeys(st)...)
		if own.Sign, err = st.EnsureCoordinatorKey(); err != nil {
			return err
		}
		own.Enc, err = st.EnsureCopyKey()

		return err
	}); err != nil {
		return err
	}
	client.MemberID, client.Keys, client.CoordinatorPub = mesh.LeaderID, own, mesh.PublicOf(own.Sign)
	copied, resp, err := client.Succession(ctx)
	if err != nil {
		return fmt.Errorf("coordinator: fetching the logins the successor renewed: %w", err)
	}
	if state, err := s.Keyring.Store.Read(); err != nil || (state.ArbiterID != "" && state.ArbiterID != copied.ArbiterID) {
		return errors.Join(ErrOtherArbiter, err)
	}
	versions := map[string]uint64{}
	for _, c := range copied.Accounts {
		versions[vault.Account{AccountUUID: c.AccountUUID}.CopyID()] = c.Version
	}
	taken, err := s.takeCopies(ctx, copied.Accounts, func(st *vault.State, own vault.Account, c mesh.AccountCopy) bool {
		// A login made here in the meantime is newer than any copy.
		return holdsCopy(st, resp.Signer, own.Number) && !own.Copy.Fresh && !c.Behind && c.Version > own.Copy.Version
	})
	if err != nil {
		return err
	}
	if err := client.Handback(ctx, versions); err != nil {
		return fmt.Errorf("coordinator: asking the successor for the baton: %w", err)
	}
	s.successionEvent(ctx, "reclaimed", AccountsAttr(taken))

	return nil
}

// holdsCopy answers whether the member that signs with key is a successor for
// account number.
func holdsCopy(st *vault.State, key ed25519.PublicKey, number int) bool {
	return slices.ContainsFunc(st.Members, func(m vault.Member) bool {
		return len(key) > 0 && key.Equal(ed25519.PublicKey(m.SignPub)) && slices.Contains(m.Successor, number)
	})
}

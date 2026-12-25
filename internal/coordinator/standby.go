package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Standby is a successor at work (docs/TEAM-MEMBER-PROPOSAL.md §10.7). It
// keeps its copy of the accounts current while the coordinator is there,
// stands in for it after an absence, and steps back when it returns.
//
// It takes over only when all of this holds: the coordinator was silent for
// After; the arbiter says that nobody holds the baton; and members would reach
// this machine through its own tunnel. A successor that cannot be reached would
// take the baton and serve nobody.
type Standby struct {
	// Server serves the successor's own vault. Its Baton is the arbiter's and
	// its AnswerKey this member's signing key.
	Server *Server
	// Holder asks whoever holds the baton, through the arbiter; Tunnel asks
	// this machine, through its own tunnel.
	Holder *mesh.Client
	Tunnel *mesh.Client
	// After is how long the coordinator is given to come back; Every how often
	// this machine looks, and renews while it stands in.
	After, Every time.Duration

	silentSince time.Time
	// note and unfitNote are the last reasons logged, so that each is logged once.
	note, unfitNote string
}

// How long a successor goes without asking for the whole copy again while no
// login changed (the members may have), and how many failed looks through its
// own tunnel make it step down.
const (
	copyEvery     = 10 * time.Minute
	maxDeafProbes = 5
)

// ErrNotSuccessor ends a standby whose copies were taken back.
var ErrNotSuccessor = errors.New("coordinator: this machine is no longer a successor; the copies it kept are deleted")

// Run follows and stands in until ctx ends or the coordinator takes the copies
// back.
func (s *Standby) Run(ctx context.Context) error {
	defer func() {
		s.Server.Keyring.Renewal.Settle(time.Minute)
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.Server.ReleaseBaton(release); err != nil {
			s.Server.Log.WarnContext(release, "giving the baton back", slog.String("error", err.Error()))
		}
	}()
	for ctx.Err() == nil {
		alone, err := s.follow(ctx)
		if err != nil {
			return err
		}
		if alone && s.takeOver(ctx) {
			s.standIn(ctx)
		}
		if !sleepFor(ctx, s.Every) {
			break
		}
	}

	return nil
}

// follow keeps the copy current for as long as somebody holds the baton: fetch
// it, offer what is newer here, wait for the next change. It answers true when
// the coordinator has been gone for long enough and nobody took its place.
func (s *Standby) follow(ctx context.Context) (bool, error) {
	var err error
	for err == nil {
		if err = s.fetch(ctx); err == nil {
			s.silentSince = time.Time{}
			s.say(ctx, "")
			// A version that moves all the time must not become a busy loop.
			if !sleepFor(ctx, min(s.Every, time.Second)) {
				return false, nil
			}
		}
	}
	var refused *mesh.AnswerError
	switch {
	case ctx.Err() != nil:
		return false, nil
	case errors.Is(err, mesh.ErrRefused), errors.As(err, &refused) && refused.Code == mesh.CodeNotSuccessor && !refused.Delegated:
		// Signed by the coordinator this machine pinned: the copies are to go.
		// Another successor's word is not enough. It may never have heard of
		// this one, whose copy may be the only one there is.
		return false, errors.Join(ErrNotSuccessor, s.forget(ctx))
	}
	// Go's clock does not run while a machine is suspended, so a successor that
	// slept does not take its own sleep for the coordinator's silence.
	now := s.Server.Now()
	if s.silentSince.IsZero() {
		s.silentSince = now
	}
	s.say(ctx, err.Error())
	if now.Sub(s.silentSince) < s.After {
		return false, nil
	}

	return s.nobodyHolds(ctx), nil
}

// fetch gets the copy, then waits until there may be another one.
func (s *Standby) fetch(ctx context.Context) error {
	copied, resp, err := s.Holder.Succession(ctx)
	if err != nil {
		return err
	}
	if err := s.store(ctx, copied, resp); err != nil {
		return err
	}
	fetched := s.Server.Now()
	for s.Server.Now().Sub(fetched) < copyEvery {
		waited, err := s.Holder.Wait(ctx, resp.Version)
		if errors.Is(err, mesh.ErrRefused) {
			// Whether the copies are to go is Succession's to answer: a
			// coordinator restored from an old backup does not know its members
			// and says so there (awaitingLogin).
			return nil
		}
		if err != nil || waited.Changed {
			return err
		}
	}

	return nil
}

// say logs a failure once, and that it ended.
func (s *Standby) say(ctx context.Context, note string) {
	if note == s.note {
		return
	}
	if s.note = note; note == "" {
		s.Server.Log.InfoContext(ctx, "the copies are current again")

		return
	}
	s.Server.Log.WarnContext(ctx, "the copies could not be brought up to date", slog.String("error", note), slog.Duration("standInAfter", s.After))
}

func (s *Standby) arbiter() *ArbiterBaton { return s.Server.Baton.(*ArbiterBaton) }

func (s *Standby) nobodyHolds(ctx context.Context) bool {
	roster, err := s.arbiter().Roster(ctx)
	if err != nil {
		s.Server.Log.WarnContext(ctx, "asking the arbiter who holds the baton", slog.String("error", err.Error()))

		return false
	}

	return roster.Holder == nil
}

// store keeps the copy just fetched and gives back what is newer here. Between
// two successors that goes for the accounts both hold, and for nothing else:
// the coordinator said which those are.
func (s *Standby) store(ctx context.Context, copied mesh.SuccessionCopy, resp mesh.SuccessionResponse) error {
	now := s.Server.Now().UTC()
	fromLeader := resp.Signer.Equal(s.Holder.CoordinatorPub)
	var newer []mesh.AccountCopy
	var stale []string
	err := s.Server.Keyring.Store.Update(ctx, func(st *vault.State) error {
		if st.ArbiterID != "" && st.ArbiterID != copied.ArbiterID {
			// Versions of two arbiters cannot be compared. The coordinator goes
			// to another one only by its operator's word that nothing here
			// counts any more; a successor has no such word to give.
			if !fromLeader {
				return nil
			}
			st.Accounts = nil
		}
		newer, stale = mergeCopy(st, copied, fromLeader, func(number int) bool {
			return fromLeader || holdsCopy(st, resp.Signer, number)
		})
		if !fromLeader {
			return nil
		}
		// The members, the word to answer for the coordinator and the epoch
		// come from the coordinator alone.
		if st.Standby == nil {
			st.Standby = &vault.Standby{}
		}
		st.Standby.CopiedAt, st.ArbiterID = now, copied.ArbiterID
		st.Epoch = max(st.Epoch, copied.Epoch)
		if copied.Delegation != nil {
			raw, err := json.Marshal(copied.Delegation)
			if err != nil {
				return err
			}
			st.Standby.Delegation = raw
		}
		st.Members = membersOf(copied)

		return nil
	})
	if err != nil {
		return fmt.Errorf("coordinator: storing the copy: %w", err)
	}
	if len(stale) > 0 {
		// One already offered under its earlier version is offered twice: the
		// sender takes the version the arbiter named and leaves the other.
		newer = append(newer, s.claimOwn(ctx, stale)...)
	}
	if len(newer) == 0 {
		return nil
	}
	taken, err := s.Holder.Offer(ctx, resp.OfferKey, mesh.SuccessionCopy{SentAt: now, Accounts: newer})
	if err != nil {
		// Offered again with the next copy.
		s.Server.Log.WarnContext(ctx, "giving the coordinator the logins renewed here", slog.String("error", err.Error()))

		return nil
	}
	if taken > 0 {
		s.Server.successionEvent(ctx, "copy-given", slog.Int("accounts", taken))
	}

	return nil
}

// mergeCopy takes into st what copied has newer, and answers what st has
// newer, and the accounts the sender is behind on and this machine may not be.
// The coordinator's copy also says which accounts there are, once it is settled;
// another successor's may cover fewer, and only those that theirs lets through
// are its to give or to get.
func mergeCopy(st *vault.State, copied mesh.SuccessionCopy, fromLeader bool, theirs func(number int) bool) (newer []mesh.AccountCopy, stale []string) {
	for _, c := range copied.Accounts {
		own := accountByUUIDIn(st, c.AccountUUID)
		switch {
		case own == nil && fromLeader:
			added := vault.Account{AccountUUID: c.AccountUUID}
			applyCopy(&added, c)
			st.Accounts = append(st.Accounts, added)
			own = &st.Accounts[len(st.Accounts)-1]
		case own == nil || !theirs(own.Number):
			continue
		case own.Copy.Version > c.Version:
			newer = append(newer, copyOf(*own))
		case own.Copy.Version < c.Version:
			applyCopy(own, c)
		}
		if c.Behind && !own.Copy.IsBehind() {
			stale = append(stale, own.CopyID())
		}
		if fromLeader {
			own.Number, own.Alias, own.Email = c.Number, c.Alias, c.Email
		}
	}
	if fromLeader {
		dropUnnamed(st, copied)
	}

	return newer, stale
}

// dropUnnamed deletes the accounts the coordinator's copy does not name. While
// the coordinator waits for a login they are kept, out of the way of its
// numbers: it may not know what it gave this machine.
func dropUnnamed(st *vault.State, copied mesh.SuccessionCopy) {
	unnamed := func(a vault.Account) bool {
		return !slices.ContainsFunc(copied.Accounts, func(c mesh.AccountCopy) bool { return c.AccountUUID == a.AccountUUID })
	}
	if !copied.Unsettled {
		st.Accounts = slices.DeleteFunc(st.Accounts, unnamed)

		return
	}
	last := 0
	for _, a := range st.Accounts {
		last = max(last, a.Number)
	}
	for i := range st.Accounts {
		if own := &st.Accounts[i]; unnamed(*own) && slices.ContainsFunc(copied.Accounts, func(c mesh.AccountCopy) bool { return c.Number == own.Number }) {
			last++
			own.Number = last
		}
	}
}

func membersOf(copied mesh.SuccessionCopy) []vault.Member {
	leader := vault.Member{ID: mesh.LeaderID, Name: "the coordinator", SignPub: copied.Leader.SignPub, EncPub: copied.Leader.EncPub}
	for _, a := range copied.Accounts {
		leader.Successor = append(leader.Successor, a.Number)
	}
	members := []vault.Member{leader}
	for _, m := range copied.Members {
		if m.ID == mesh.LeaderID {
			continue
		}
		members = append(members, vault.Member{
			ID: m.ID, Name: m.Name, Code: m.Code, SignPub: m.SignPub, EncPub: m.EncPub,
			Accounts: m.Accounts, Successor: m.Successor, Person: m.Person,
		})
	}

	return members
}

// claimOwn, for the accounts named by ids, covers a stop between announcing a
// renewal and recording it: the arbiter's last version of an account is this
// machine's own, and only this machine has what is left of that renewal. Its
// login goes to the coordinator under that version; if the renewal did land,
// the login is spent and somebody has to log in again, as nobody else could
// have told.
func (s *Standby) claimOwn(ctx context.Context, ids []string) []mesh.AccountCopy {
	roster, err := s.arbiter().Roster(ctx)
	if err != nil {
		return nil
	}
	var claimed []mesh.AccountCopy
	err = s.Server.Keyring.Store.Update(ctx, func(st *vault.State) error {
		claimed = nil
		if roster.Arbiter != st.ArbiterID {
			return nil
		}
		for i := range st.Accounts {
			own := &st.Accounts[i]
			for _, v := range roster.Versions {
				if v.Mine && v.Account == own.CopyID() && slices.Contains(ids, v.Account) && v.Version > own.Copy.Version {
					own.Copy = vault.CopyState{Version: v.Version}
					claimed = append(claimed, copyOf(*own))
				}
			}
		}

		return nil
	})
	if err != nil {
		s.Server.Log.WarnContext(ctx, "claiming a renewal made here", slog.String("error", err.Error()))

		return nil
	}

	return claimed
}

// takeOver makes this machine the coordinator, when it can be one.
func (s *Standby) takeOver(ctx context.Context) bool {
	log := s.Server.Log
	state, err := s.Server.Keyring.Store.Read()
	if err != nil {
		log.ErrorContext(ctx, "standing in: reading the copies", slog.String("error", err.Error()))

		return false
	}
	if why := s.unfit(state); why != "" {
		return s.staysOut(ctx, why)
	}
	if _, err := s.Tunnel.Probe(ctx); err != nil {
		return s.staysOut(ctx, "members would not reach this machine through its tunnel: "+err.Error())
	}
	epoch, err := s.Server.TakeRole(ctx)
	if err != nil {
		return s.staysOut(ctx, err.Error())
	}
	s.Server.successionEvent(ctx, "took", slog.Uint64("epoch", epoch))
	// The arbiter has just said which copies are behind.
	if state, err = s.Server.Keyring.Store.Read(); err == nil {
		if why := s.unfit(state); why != "" {
			s.stepDown(ctx, why)

			return s.staysOut(ctx, why)
		}
	}
	s.unfitNote = ""

	return true
}

// staysOut logs why this machine does not take over, once per reason, and
// answers false.
func (s *Standby) staysOut(ctx context.Context, why string) bool {
	if why != s.unfitNote {
		s.unfitNote = why
		s.Server.Log.WarnContext(ctx, "not standing in for the coordinator", slog.String("because", why))
	}

	return false
}

// unfit is why this machine could not serve anybody, or "".
func (s *Standby) unfit(state *vault.State) string {
	if state.Standby == nil {
		return "it has no copy yet"
	}
	var d mesh.Delegation
	if json.Unmarshal(state.Standby.Delegation, &d) != nil || !s.Server.Now().Before(d.NotAfter) {
		return "the coordinator's permission to answer for it has expired"
	}
	if !slices.ContainsFunc(state.Accounts, func(a vault.Account) bool {
		return !a.Quarantined && !a.Copy.IsBehind() && a.HasRefreshToken()
	}) {
		return "none of its copies can be renewed"
	}

	return ""
}

// standIn is the coordinator's work, until the baton is given back or lost,
// members can no longer reach this machine, or it could serve them nothing.
func (s *Standby) standIn(ctx context.Context) {
	deaf := 0
	for {
		s.Server.CheckOnce(ctx)
		if !sleepFor(ctx, s.Every) {
			return
		}
		lease := s.Server.lease.Load()
		if lease == nil {
			break
		}
		if !s.Server.Now().Before(lease.ExpiresAt) {
			s.stepDown(ctx, "the arbiter does not extend the baton")

			break
		}
		if state, err := s.Server.Keyring.Store.Read(); err == nil {
			if why := s.unfit(state); why != "" {
				s.stepDown(ctx, why)

				break
			}
		}
		if _, err := s.Tunnel.Probe(ctx); err == nil {
			deaf = 0
		} else if deaf++; deaf >= maxDeafProbes {
			s.stepDown(ctx, "members do not reach this machine through its tunnel: "+err.Error())

			break
		}
	}
	s.silentSince = time.Time{}
}

func (s *Standby) stepDown(ctx context.Context, why string) {
	s.Server.Log.WarnContext(ctx, "no longer standing in for the coordinator", slog.String("because", why))
	if err := s.Server.ReleaseBaton(ctx); err != nil {
		s.Server.Log.WarnContext(ctx, "giving the baton back", slog.String("error", err.Error()))
	}
	s.Server.successionEvent(ctx, "stepped-down")
}

// forget deletes the copies.
func (s *Standby) forget(ctx context.Context) error {
	return s.Server.Keyring.Store.Update(ctx, func(st *vault.State) error {
		*st = vault.State{Version: st.Version, Epoch: st.Epoch}

		return nil
	})
}

func sleepFor(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

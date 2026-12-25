package coordinator

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A coordinator and two successors through random sequences of what happens to
// machines and what an operator types: stops, suspensions, crashes between an
// announcement and its renewal, networks that fail, logins, names given and
// taken, disks lost and restored from the newest backup or an older one.
// However it goes, no refresh token is used twice, and with everybody back and
// named again the coordinator has a login that works of every account.
//
// KYOMEI_SEQUENCES=FIRST:COUNT runs others than the few of every run.

type world struct {
	t          *testing.T
	ctx        context.Context
	pairs      [2]*pair // one coordinator, and a successor each
	ids        [2]string
	accounts   [2][]int
	seed, draw int
	leaderUp   bool // its kyomeid runs
	up         [2]bool
	old, fresh *vault.Bundle // backups: some earlier one, and the newest
	trace      []string
}

func (w *world) note(format string, a ...any) { w.trace = append(w.trace, fmt.Sprintf(format, a...)) }

// pick is the next number of the sequence, below n: always the same for a seed.
func (w *world) pick(n int) int {
	w.draw++
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%d", w.seed, w.draw))

	return int(binary.BigEndian.Uint16(sum[:2])) % n
}

func (w *world) leader() *machine     { return w.pairs[0].leader }
func (w *world) clock() *shiftedClock { return w.pairs[0].clock }

// leases is the heartbeat of every machine that is on.
func (w *world) leases() {
	if w.leaderUp {
		w.leader().server.refreshBaton(w.ctx, w.clock().Now())
	}
	for i, up := range w.up {
		if up {
			w.pairs[i].successor.server.refreshBaton(w.ctx, w.clock().Now())
		}
	}
}

// follow is one turn of a successor that does not stand in (Standby.follow,
// without its waiting).
func (w *world) follow(i int) {
	s := w.pairs[i].standby
	if s.Server.lease.Load() != nil {
		return
	}
	copied, resp, err := s.Holder.Succession(w.ctx)
	if err == nil {
		err = s.store(w.ctx, copied, resp)
	}
	var refused *mesh.AnswerError
	if errors.Is(err, mesh.ErrRefused) || errors.As(err, &refused) && refused.Code == mesh.CodeNotSuccessor && !refused.Delegated {
		w.note("  S%d deletes its copies", i)
		err = s.forget(w.ctx)
	}
	if err != nil {
		w.note("  S%d: %.90v", i, err)
	}
}

func (w *world) start() {
	m := w.leader()
	m.up.Store(true)
	if m.server.lease.Load() != nil {
		// It wakes, and finds out at its next check.
		m.server.refreshBaton(w.ctx, w.clock().Now())
		if w.leaderUp = m.server.lease.Load() != nil; w.leaderUp {
			return
		}
	}
	m.server.named = nil
	ctx, cancel := context.WithTimeout(w.ctx, 1500*time.Millisecond)
	defer cancel()
	_, err := m.server.TakeRoleBack(ctx, w.pairs[0].reclaimer(w.t), 10*time.Millisecond)
	if w.leaderUp = err == nil; err != nil {
		w.note("  the coordinator does not start: %.90v", err)

		return
	}
	w.check()
}

// check is one of the coordinator's, with the backup kyomeid takes.
func (w *world) check() {
	w.leader().server.CheckOnce(w.ctx)
	backup := w.leader().read(w.t).Backup(w.clock().Now())
	if w.old == nil || w.pick(4) == 0 {
		w.old = w.fresh
	}
	w.fresh = &backup
}

// names is `kyomei team successor`, with the rules of the command.
func (w *world) names(i int, accounts []int) {
	m := w.leader()
	state := m.read(w.t)
	_, going, err := state.SetSuccessor(w.ids[i], accounts)
	if err != nil {
		w.note("  refused: %v", err)

		return
	}
	roster, err := m.arbiter.Roster(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, n := range going {
		a, err := state.Resolve(fmt.Sprint(n))
		if err != nil {
			w.t.Fatal(err)
		}
		if a.Copy.IsBehind() || slices.ContainsFunc(roster.Versions, func(v AnnouncedVersion) bool {
			return !a.Copy.Fresh && v.Account == a.CopyID() && (!v.Mine || a.Copy.Restored) && v.Version > a.Copy.Version
		}) {
			w.note("  refused: the login that works is there")

			return
		}
	}
	if err := m.arbiter.SetSuccessors(w.ctx, NamedSuccessors(state)); err != nil {
		w.t.Fatal(err)
	}
	w.pairs[0].names(w.t, w.ids[i], accounts...)
	for _, n := range going {
		_, err := m.server.Keyring.Renewal.EnsureFresh(w.ctx, fmt.Sprint(n), endsEveryBadge)
		w.note("  ending the copy of %d: %.60v", n, err)
	}
}

// restore puts a backup in the place of the coordinator's vault, and has the
// operator log in again where that is the only way (lost).
func (w *world) restore() {
	backup, which := w.fresh, "newest"
	if w.old != nil && w.pick(2) == 0 {
		backup, which = w.old, "older"
	}
	w.note("the coordinator's disk dies; its %s backup is restored", which)
	w.leader().server.lease.Store(nil)
	w.leader().restores(w.t, *backup)
	for n := 1; n <= 2; n++ {
		if w.lost(n) {
			w.note("  account %d was lost with the disk: a new login", n)
			w.login(n)
		}
	}
}

// lost answers whether the login of account n went with the coordinator's disk:
// the backup is older than a renewal it made for itself alone, or it announced
// one whose result no successor got -- and whether that one was made at all,
// nobody can tell any more.
func (w *world) lost(n int) bool {
	roster, err := w.leader().arbiter.Roster(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	a := w.leader().account(w.t, n)
	held := a.Copy.Version
	for _, p := range w.pairs {
		if own := accountByUUIDIn(p.successor.read(w.t), a.AccountUUID); own != nil {
			held = max(held, own.Copy.Version)
		}
	}
	if held == a.Copy.Version && !w.pairs[0].works(w.t, a) {
		return true
	}

	return slices.ContainsFunc(roster.Versions, func(v AnnouncedVersion) bool {
		return v.Account == a.CopyID() && v.Mine && v.Version > held
	})
}

func (w *world) login(n int) {
	w.leader().update(w.t, func(st *vault.State) error {
		st.Upsert(w.pairs[0].upstream.account(w.t, n, 8*time.Hour))

		return nil
	})
}

func (w *world) somewhere(n int) bool {
	for _, m := range []*machine{w.leader(), w.pairs[0].successor, w.pairs[1].successor} {
		if slices.ContainsFunc(m.read(w.t).Accounts, func(a vault.Account) bool {
			return a.AccountUUID == fmt.Sprintf("acct-%d", n) && w.pairs[0].works(w.t, a)
		}) {
			return true
		}
	}

	return false
}

// dies announces a renewal and stops before making it.
func (w *world) dies(i int) {
	m, who := w.leader(), "the coordinator"
	if !w.leaderUp {
		m, who = w.pairs[i].successor, fmt.Sprintf("S%d", i)
	}
	lease := m.server.lease.Load()
	if lease == nil || (m != w.leader() && !w.up[i]) {
		return
	}
	state, n := m.read(w.t), 1+w.pick(2)
	a, err := state.Resolve(fmt.Sprint(n))
	if err != nil || a.Copy.IsBehind() || a.Copy.Restored || (!state.Shared(n) && a.Copy.Alone()) {
		return
	}
	version, err := m.arbiter.Announce(w.ctx, lease.Epoch, a.CopyID(), a.Copy)
	w.note("%s announces a renewal of %d (version %d, %v) and dies", who, n, version, err)
	_ = m.arbiter.Release(w.ctx, *lease)
	m.server.lease.Store(nil)
	m.up.Store(false)
	if m == w.leader() {
		w.leaderUp = false
	} else {
		w.up[i] = false
	}
}

func (w *world) step() {
	i := w.pick(2)
	leader, successor, standby := w.leader(), w.pairs[i].successor, w.pairs[i].standby
	switch op := w.pick(18); {
	case op < 2:
		d := []time.Duration{10 * time.Minute, time.Hour, 4 * time.Hour, 7*time.Hour + 30*time.Minute}[w.pick(4)]
		w.note("%s pass", d)
		w.clock().Advance(d)
		w.leases()
	case op == 2 && w.leaderUp:
		w.note("the coordinator stops")
		_ = leader.server.ReleaseBaton(w.ctx)
		leader.up.Store(false)
		w.leaderUp = false
	case op == 3 && w.leaderUp:
		w.note("the coordinator is suspended")
		leader.vanish(w.t)
		w.leaderUp = false
	case (op == 4 || op == 5) && !w.leaderUp:
		w.note("the coordinator starts")
		w.start()
	case op == 4 || op == 5:
		w.note("the coordinator checks")
		w.leases()
		w.check()
	case op >= 6 && op <= 8 && w.up[i]:
		w.note("S%d follows", i)
		w.follow(i)
	case op == 9 || op == 10:
		if w.up[i] && !w.leaderUp && successor.server.lease.Load() == nil && standby.nobodyHolds(w.ctx) {
			w.note("S%d takes over: %t", i, standby.takeOver(w.ctx))
		}
	case op == 11 && w.up[i] && successor.server.lease.Load() != nil:
		w.note("S%d checks", i)
		successor.server.CheckOnce(w.ctx)
	case op == 12 && w.up[i]:
		stops := w.pick(2) == 0
		w.note("S%d goes (stopped %t, or suspended)", i, stops)
		if lease := successor.server.lease.Load(); lease != nil {
			_ = successor.arbiter.Release(w.ctx, *lease)
			if stops {
				successor.server.lease.Store(nil)
			}
		}
		successor.up.Store(false)
		w.up[i] = false
	case op == 12:
		w.note("S%d is back", i)
		successor.up.Store(true)
		w.up[i] = true
		if successor.server.lease.Load() != nil {
			successor.server.CheckOnce(w.ctx)
		}
	case op == 13:
		n := 1 + w.pick(2)
		_, err := leader.server.Keyring.Renewal.EnsureFresh(w.ctx, fmt.Sprint(n), endsEveryBadge)
		w.note("$ kyomei renew %d: %.70v", n, err)
	case op == 14 && w.pick(3) == 0:
		n := 1 + w.pick(2)
		w.note("$ kyomei add (%d)", n)
		w.login(n)
	case op == 15:
		accounts := w.accounts[i]
		if len(leader.read(w.t).FindMember(w.ids[i]).Successor) > 0 {
			accounts = accounts[:w.pick(len(accounts))] // none, or one of two
		}
		w.note("$ kyomei team successor S%d %v", i, accounts)
		w.names(i, accounts)
	case op == 16 && w.pick(2) == 0:
		w.note("the next renewal fails")
		w.pairs[0].upstream.Fail = errors.New("no network")
	case op == 16:
		w.dies(i)
	case op == 17 && !w.leaderUp && w.fresh != nil && w.pick(2) == 0:
		w.restore()
	}
}

// settle brings everybody back, the operator naming both successors again.
func (w *world) settle() {
	w.note("-- everybody is back")
	w.pairs[0].upstream.Fail = nil
	for i := range w.up {
		w.up[i] = true
		w.pairs[i].successor.up.Store(true)
		w.pairs[i].successor.server.refreshBaton(w.ctx, w.clock().Now())
		w.names(i, w.accounts[i])
	}
	for range 6 {
		if !w.leaderUp {
			w.start()
		}
		w.follow(0)
		w.follow(1)
		if w.leaderUp {
			w.leases()
			w.check()
		}
	}
}

func (w *world) reused() bool {
	w.pairs[0].upstream.mu.Lock()
	defer w.pairs[0].upstream.mu.Unlock()

	return len(w.pairs[0].upstream.Reused) > 0
}

func (w *world) fail(format string, a ...any) {
	w.t.Errorf("%s\n%s", fmt.Sprintf(format, a...), strings.Join(w.trace, "\n"))
}

func TestNoSequenceLosesAnAccount(t *testing.T) {
	first, count, steps := 1, 16, 60
	if which := os.Getenv("KYOMEI_SEQUENCES"); which != "" {
		if _, err := fmt.Sscanf(which, "%d:%d", &first, &count); err != nil {
			t.Fatalf("KYOMEI_SEQUENCES=%q, want FIRST:COUNT", which)
		}
	}
	for seed := first; seed < first+count; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			p := newPair(t)
			w := &world{
				t: t, ctx: context.Background(), seed: seed,
				ids: [2]string{firstSuccessor, secondSuccessor}, accounts: [2][]int{{1, 2}, {1, 2}},
				leaderUp: true, up: [2]bool{true, true},
			}
			if seed%3 > 0 {
				w.accounts[seed%3-1] = []int{seed % 3}
			}
			p.names(t, firstSuccessor, w.accounts[0]...)
			p.leader.server.CheckOnce(w.ctx)
			p.copied(t)
			w.pairs = [2]*pair{p, p.second(t, w.accounts[1]...)}
			w.check()
			for range steps {
				if w.step(); w.reused() {
					w.fail("a spent refresh token was used again")

					return
				}
			}
			w.settle()
			if w.reused() {
				w.fail("a spent refresh token was used again")
			}
			if !w.leaderUp {
				w.fail("the coordinator could not come back")

				return
			}
			for n := 1; n <= 2; n++ {
				if a := w.leader().account(t, n); a.Copy.IsBehind() || a.Quarantined || !p.works(t, a) {
					w.fail("account %d: %+v, quarantined %t, works %t; somebody has a login that works: %t", n, a.Copy, a.Quarantined, p.works(t, a), w.somewhere(n))
				}
			}
		})
	}
}

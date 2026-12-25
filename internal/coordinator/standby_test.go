package coordinator

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// eventually waits for what another goroutine is about to do.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for range 1000 {
		if done() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("it never happened: %s", what)
}

// The loop itself, from the first copy to the coordinator's return.
func TestAStandbyFollowsStandsInAndStepsBack(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := newPair(t)
	ended := make(chan error, 1)
	go func() { ended <- p.standby.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("the standby ended with %v", err)
		}
	}()
	eventually(t, "the first copy", func() bool { return p.successor.read(t).Standby != nil })

	// A renewal reaches the copy without anybody asking.
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the renewed login in the copy", func() bool {
		return refreshOf(t, p.successor.account(t, 1)) == refreshOf(t, p.leader.account(t, 1))
	})

	p.leader.vanish(t)
	time.Sleep(50 * time.Millisecond)
	if p.successor.server.lease.Load() != nil {
		t.Fatal("the successor did not wait for the coordinator")
	}
	// It may not have noticed the silence yet when the clock first moves.
	for range 5 {
		if p.successor.server.lease.Load() != nil {
			break
		}
		p.clock.Advance(p.standby.After)
		time.Sleep(200 * time.Millisecond)
	}
	eventually(t, "the successor standing in", func() bool { return p.successor.server.lease.Load() != nil })

	p.leader.up.Store(true)
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	at := p.successor.read(t).Standby.CopiedAt
	eventually(t, "the successor following again", func() bool { return p.successor.read(t).Standby.CopiedAt.After(at) })
	p.noReuse(t)
}

// A successor whose tunnel is down would take the baton and serve nobody.
func TestASuccessorNobodyReachesDoesNotTakeOver(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.successor.up.Store(false)
	if p.standby.takeOver(ctx) {
		t.Fatal("it took over behind a tunnel that answers nothing")
	}
	// Another machine answering at its address is not this one.
	p.successor.up.Store(true)
	p.standby.Tunnel.CoordinatorPub = pub(newKey(t))
	if p.standby.takeOver(ctx) {
		t.Fatal("it took over behind a tunnel that leads to another machine")
	}
}

// A coordinator behind a dead tunnel still holds the baton and still renews:
// it is not gone, however silent.
func TestASuccessorLeavesACoordinatorThatStillHoldsTheBaton(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.up.Store(false)
	for range 2 {
		if alone, err := p.standby.follow(ctx); alone || err != nil {
			t.Fatalf("alone = %t, err = %v; want it to go on waiting", alone, err)
		}
		p.clock.Advance(2 * p.standby.After)
	}
}

func TestASuccessorThatStopsBeingReachedStepsDown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.successor.up.Store(false)
	p.standby.standIn(ctx)
	if ctx.Err() != nil {
		t.Fatal("it never stepped down")
	}
	if p.successor.server.lease.Load() != nil || p.successor.read(t).Baton != nil {
		t.Error("it stepped down and kept the baton")
	}
	if !p.standby.nobodyHolds(ctx) {
		t.Error("the arbiter still names it as the holder")
	}
}

// An arbiter that stopped answering takes the baton with it when the lease
// ends.
func TestASuccessorStepsDownWhenItsLeaseEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.successor.arbiter.URL = "http://127.0.0.1:1"
	p.clock.Advance(6 * time.Minute)
	p.standby.standIn(ctx)
	if ctx.Err() != nil {
		t.Fatal("it never stepped down")
	}
}

func TestATakenBackCopyIsDeleted(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.update(t, func(st *vault.State) error {
		_, dropped, err := st.SetSuccessor("aaaaaaaa0001", nil)
		if len(dropped) != 1 || dropped[0] != 1 {
			t.Errorf("dropped = %v, want account 1", dropped)
		}

		return err
	})
	p.leader.server.CheckOnce(ctx)
	if _, err := p.standby.follow(ctx); !errors.Is(err, ErrNotSuccessor) {
		t.Fatalf("following after the copies were taken back: %v, want ErrNotSuccessor", err)
	}
	if n := len(p.successor.read(t).Accounts); n != 0 {
		t.Errorf("%d logins stayed on a machine that is no longer a successor", n)
	}
	// And the arbiter would not have it either.
	p.leader.vanish(t)
	if _, err := p.successor.arbiter.Take(ctx, "aaaaaaaa0001", time.Minute, time.Now()); !errors.Is(err, ErrArbiterRefused) {
		t.Errorf("a former successor taking the baton: %v, want ErrArbiterRefused", err)
	}
}

func TestASuccessorWithoutAValidPermissionDoesNotTakeOver(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	if p.standby.takeOver(ctx) {
		t.Fatal("it took over with no copy")
	}
	p.copied(t)
	p.leader.vanish(t)
	p.clock.Advance(mesh.DelegationLife + time.Hour)
	if p.standby.takeOver(ctx) {
		t.Fatal("it took over with a permission that ended")
	}
}

// The coordinator renewed and went before the successor heard: the copy may be
// spent, so the successor does not use it, and with nothing else to serve it
// does not stand in.
func TestASuccessorDoesNotUseACopyTheCoordinatorRenewed(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	p.leader.vanish(t)
	if p.standby.takeOver(ctx) {
		t.Fatal("it stood in with only a spent copy")
	}
	if !p.successor.account(t, 1).Copy.IsBehind() {
		t.Error("the successor does not know its copy is old")
	}
	if _, err := p.successor.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); !errors.Is(err, refresh.ErrCopyBehind) {
		t.Errorf("renewing a spent copy: %v, want ErrCopyBehind", err)
	}
	p.noReuse(t)
}

// The successor announced a renewal and stopped before recording it. Nobody
// else can say what became of it, so its login goes back under that version
// and the coordinator goes on.
func TestARenewalAnnouncedAndNeverRecordedDoesNotLockTheAccount(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	own := p.successor.account(t, 1)
	lease := p.successor.server.lease.Load()
	if _, err := p.successor.arbiter.Announce(ctx, lease.Epoch, own.CopyID(), own.Copy); err != nil {
		t.Fatal(err)
	}
	p.successor.vanish(t)

	p.leader.up.Store(true)
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	if !p.leader.account(t, 1).Copy.IsBehind() {
		t.Fatal("the coordinator does not know of the announcement")
	}
	p.copied(t)
	if p.leader.account(t, 1).Copy.IsBehind() {
		t.Fatal("the successor came back and the account is still locked")
	}
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Errorf("renewing afterwards: %v", err)
	}
	p.noReuse(t)
}

// With two successors, the second follows the first while it stands in, and
// gives it nothing it did not ask for.
func TestASecondSuccessorFollowsTheFirst(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		t.Fatal(err)
	}
	p.leader.update(t, func(st *vault.State) error {
		st.Members = append(st.Members, approved("aaaaaaaa0003", keys, []int{1}, nil))
		_, _, err := st.SetSuccessor("aaaaaaaa0003", []int{1})

		return err
	})
	p.leader.server.CheckOnce(ctx)
	second := newMachine(t, "aaaaaaaa0003", p.url, keys.Sign, p.clock, p.upstream)
	second.server.AnswerKey = keys.Sign
	second.open(t)
	holder := *p.standby.Holder
	holder.MemberID, holder.Keys = "aaaaaaaa0003", keys
	follower := &pair{standby: &Standby{Server: second.server, Holder: &holder, After: time.Minute, Every: time.Millisecond}}
	follower.copied(t)
	p.copied(t)
	delegated := string(second.read(t).Standby.Delegation)

	p.leader.vanish(t)
	p.takesOver(t)
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	p.successor.server.refreshBaton(ctx, p.clock.Now())
	p.successor.server.CheckOnce(ctx)
	follower.copied(t)
	if refreshOf(t, second.account(t, 1)) != refreshOf(t, p.successor.account(t, 1)) {
		t.Error("the second successor did not follow the first one's renewal")
	}
	if state := second.read(t); string(state.Standby.Delegation) != delegated || len(state.Members) == 0 {
		t.Error("the first successor changed what only the coordinator may say")
	}
	if _, err := second.server.TakeRole(ctx); !errors.Is(err, ErrBatonHeld) {
		t.Errorf("the second successor taking a held baton: %v", err)
	}
	p.noReuse(t)
}

func TestTheSuccessorsAreNamedToTheArbiterWheneverTheyChange(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		t.Fatal(err)
	}
	stranger := keys.Sign
	take := func(key ed25519.PrivateKey) error {
		_, err := arbiterFor(p.url, key).Take(ctx, "x", time.Minute, time.Now())

		return err
	}
	// Admitted: held by the coordinator. Not admitted: refused.
	if err := take(p.keys.Sign); !errors.Is(err, ErrBatonHeld) {
		t.Errorf("a named successor: %v, want ErrBatonHeld", err)
	}
	if err := take(stranger); !errors.Is(err, ErrArbiterRefused) {
		t.Errorf("a stranger: %v, want ErrArbiterRefused", err)
	}
	p.leader.update(t, func(st *vault.State) error {
		st.Members = append(st.Members, approved("aaaaaaaa0004", keys, []int{2}, []int{2}))

		return nil
	})
	p.leader.server.CheckOnce(ctx)
	if err := take(stranger); !errors.Is(err, ErrBatonHeld) {
		t.Errorf("a successor named since: %v, want ErrBatonHeld", err)
	}
}

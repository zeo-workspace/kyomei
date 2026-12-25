package coordinator

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// What the arbiter's word is worth: a new arbiter, or one without its memory,
// knows of no renewal; a successor at the arbiter decides nothing beyond its
// own accounts; and a renewal it heard of reaches its end (second independent
// review, 2026-12-24).

// forgets replaces the arbiter: another one, which knows the coordinator alone.
func (p *pair) forgets(t *testing.T) {
	t.Helper()
	url, _ := startArbiter(t, "", pub(p.leader.arbiter.Key))
	p.leader.arbiter.URL, p.successor.arbiter.URL, p.standby.Holder.BaseURL, p.url = url, url, url, url
}

// The coordinator does not go on with an arbiter that did not number the copies
// that are out, whichever way it finds it: started again, or moved to it.
func TestAnotherArbiterStopsTheCoordinatorWhileCopiesAreOut(t *testing.T) {
	ctx := context.Background()
	for name, before := range map[string]func(t *testing.T, p *pair){
		"nothing happened": func(*testing.T, *pair) {},
		"the successor renewed": func(t *testing.T, p *pair) {
			p.leader.vanish(t)
			p.takesOver(t)
			p.renewsAsSuccessor(ctx, p.successor)
		},
		"the successor was removed, its copy not ended": func(t *testing.T, p *pair) { p.names(t, firstSuccessor) },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			p.copied(t)
			before(t, p)
			p.forgets(t)
			p.leader.server.lease.Store(nil)
			if _, err := p.leader.server.TakeRole(ctx); !errors.Is(err, ErrOtherArbiter) {
				t.Fatalf("starting with an arbiter that knows of nothing: %v, want ErrOtherArbiter", err)
			}
			roster, err := p.leader.arbiter.Roster(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if roster.Holder != nil {
				t.Error("it stays out and keeps the baton")
			}
			calls := p.upstream.Calls
			p.leader.server.CheckOnce(ctx)
			if p.upstream.Calls != calls {
				t.Error("it renewed all the same")
			}
			p.noReuse(t)
		})
	}
}

// Once no copy is out, any arbiter will do.
func TestAnotherArbiterIsTakenWhenNoCopyIsOut(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.names(t, firstSuccessor)
	p.leader.server.CheckOnce(ctx)
	p.forgets(t)
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	p.names(t, firstSuccessor, 1)
	p.leader.server.named = nil
	p.leader.server.CheckOnce(ctx)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	p.comesBack(t)
	if !p.works(t, p.leader.account(t, 1)) {
		t.Error("with the new arbiter the coordinator came back without the renewed login")
	}
	p.noReuse(t)
}

// The arbiter is gone for good, by the operator's word (the vault's side of
// `kyomei team successor --remove --force`). The members saw the successor's
// epochs, and the successor's old copy is of versions that mean nothing now.
func TestGivingUpTheArbiterStartsOverAboveEveryEpoch(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	for turn := range 3 {
		if turn > 0 {
			p.standby.stepDown(ctx, "test")
		}
		p.standby.silentSince = time.Time{}
		p.takesOver(t)
	}
	p.successor.update(t, func(st *vault.State) error {
		st.Accounts[0].Copy.Version = 40 // a long time there

		return nil
	})
	seen := p.successor.server.epoch.Load()

	p.forgets(t)
	p.names(t, firstSuccessor)
	p.leader.update(t, func(st *vault.State) error {
		st.LoseArbiter()

		return nil
	})
	p.leader.up.Store(true)
	p.leader.server.named = nil
	got, err := p.leader.server.TakeRole(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got <= seen {
		t.Errorf("the members have seen epoch %d from the successor and refuse the coordinator under %d", seen, got)
	}
	p.names(t, firstSuccessor, 1)
	p.leader.server.CheckOnce(ctx)
	p.copied(t)
	if a, b := p.successor.account(t, 1), p.leader.account(t, 1); refreshOf(t, a) != refreshOf(t, b) || a.Copy != b.Copy {
		t.Errorf("the successor kept a copy of the old arbiter's: %+v, the coordinator has %+v", a.Copy, b.Copy)
	}
	p.leader.renewsNow(t)
	p.noReuse(t)
}

// A successor that follows one arbiter does not take a fellow's copy that was
// numbered by another.
func TestAFellowsCopyFromAnotherArbiterIsLeft(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	other := p.second(t, 1)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	copied, resp, err := other.standby.Holder.Succession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copied.ArbiterID, copied.Accounts[0].Version = "another", 90
	if err := other.standby.store(ctx, copied, resp); err != nil {
		t.Fatal(err)
	}
	if got := other.successor.account(t, 1).Copy.Version; got == 90 {
		t.Error("a version of another arbiter replaced the copy")
	}
}

// The same for a coordinator back from an absence, and for a successor's own
// announcements.
func TestNothingIsTakenOrClaimedAcrossArbiters(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	had := refreshOf(t, p.leader.account(t, 1))
	p.leader.update(t, func(st *vault.State) error {
		st.ArbiterID = "another"

		return nil
	})
	p.leader.up.Store(true)
	if _, err := p.leader.server.TakeRoleBack(ctx, p.reclaimer(t), 5*time.Millisecond); !errors.Is(err, ErrOtherArbiter) {
		t.Errorf("taking the baton back: %v, want ErrOtherArbiter", err)
	}
	if refreshOf(t, p.leader.account(t, 1)) != had {
		t.Error("a copy numbered by another arbiter was taken")
	}

	one := p.successor.account(t, 1)
	if _, err := p.successor.arbiter.Announce(ctx, p.successor.server.lease.Load().Epoch, one.CopyID(), one.Copy); err != nil {
		t.Fatal(err)
	}
	p.successor.update(t, func(st *vault.State) error {
		st.ArbiterID = "another"

		return nil
	})
	if got := p.standby.claimOwn(ctx, []string{one.CopyID()}); len(got) != 0 {
		t.Errorf("an announcement at another arbiter was claimed: version %d", got[0].Version)
	}
}

func TestWhatTheArbitersVersionMakesOfALogin(t *testing.T) {
	s := &Server{Keyring: &Keyring{}, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	account := vault.Account{AccountUUID: "acct-1"}
	for name, tc := range map[string]struct {
		held, want vault.CopyState
		version    uint64
		mine       bool
	}{
		"nothing new":                      {vault.CopyState{Version: 3}, vault.CopyState{Version: 3}, 3, true},
		"renewed elsewhere":                {vault.CopyState{Version: 3}, vault.CopyState{Version: 3, Behind: 4}, 4, false},
		"announced here, not recorded":     {vault.CopyState{Version: 3}, vault.CopyState{Version: 4}, 4, true},
		"the same, from a backup":          {vault.CopyState{Version: 3, Restored: true}, vault.CopyState{Version: 3, Behind: 4}, 4, true},
		"a backup that is current":         {vault.CopyState{Version: 3, Restored: true}, vault.CopyState{Version: 3}, 3, true},
		"an old login it was sent":         {vault.CopyState{Version: 3, Behind: 4}, vault.CopyState{Version: 3, Behind: 5}, 5, true},
		"a new arbiter's lower number":     {vault.CopyState{Version: 3, Behind: 4}, vault.CopyState{Version: 3, Behind: 4}, 1, false},
		"a login of its own":               {vault.CopyState{Version: 3, Fresh: true}, vault.CopyState{Version: 3, Fresh: true}, 9, false},
		"this vault's alone":               {vault.CopyState{Version: 3, Ended: true}, vault.CopyState{Version: 3, Ended: true}, 9, false},
		"from before anybody was a member": {vault.CopyState{Restored: true}, vault.CopyState{Behind: 1}, 1, true},
	} {
		account.Copy = tc.held
		s.compareVersion(context.Background(), &account, []AnnouncedVersion{
			{Account: "somebody else's", Version: 99}, {Account: account.CopyID(), Version: tc.version, Mine: tc.mine},
		})
		if account.Copy != tc.want {
			t.Errorf("%s: %+v, want %+v", name, account.Copy, tc.want)
		}
	}
}

// The renewal itself hears that the login is an old one, should nothing before
// have said so, and the vault keeps that.
func TestTheArbitersRefusalIsKept(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	old := p.leader.account(t, 1)
	p.comesBack(t)
	p.leader.update(t, func(st *vault.State) error {
		st.Accounts[0].OAuth, st.Accounts[0].Copy = old.OAuth, old.Copy

		return nil
	})
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); !errors.Is(err, refresh.ErrCopyBehind) {
		t.Errorf("renewing an old login: %v, want ErrCopyBehind", err)
	}
	if !p.leader.account(t, 1).Copy.IsBehind() {
		t.Error("the vault forgot what the arbiter said")
	}
	p.noReuse(t)
}

// A Worker that was deleted answers with a page of Cloudflare's. That is not
// the arbiter refusing.
func TestAPageInTheArbitersPlaceIsNotARefusal(t *testing.T) {
	answer := http.StatusNotFound
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(answer)
		_, _ = w.Write([]byte("<!doctype html><title>There is nothing here yet</title>"))
	}))
	defer ts.Close()
	arbiter := arbiterFor(ts.URL, newKey(t))
	for _, answer = range []int{http.StatusNotFound, http.StatusOK, http.StatusBadGateway} {
		_, roster := arbiter.Roster(context.Background())
		_, take := arbiter.Take(context.Background(), "x", time.Minute, time.Now())
		for op, err := range map[string]error{"roster": roster, "take": take} {
			if err == nil || errors.Is(err, ErrArbiterRefused) {
				t.Errorf("%s answered %d with a page: %v", op, answer, err)
			}
		}
	}
}

// A successor for account 1 has no say in account 2, not even at the arbiter.
func TestASuccessorCannotEndAnotherAccountsLogin(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	other := p.second(t, 2)
	p.copied(t)
	two := p.leader.account(t, 2)
	p.leader.vanish(t)
	p.takesOver(t)
	epoch := p.successor.server.lease.Load().Epoch
	for _, held := range []vault.CopyState{two.Copy, {Version: two.Copy.Version, Fresh: true}} {
		if _, err := p.successor.arbiter.Announce(ctx, epoch, two.CopyID(), held); !errors.Is(err, ErrNotNamed) {
			t.Errorf("announcing a renewal of an account it was not given, from %+v: %v, want ErrNotNamed", held, err)
		}
	}
	p.comesBack(t)
	other.copied(t)
	if got := p.leader.account(t, 2); got.Copy.IsBehind() || !p.works(t, got) {
		t.Errorf("account 2 is locked: %+v", got.Copy)
	}
}

// Neither can it push the epoch to where no coordinator can follow.
func TestASuccessorCannotShutTheCoordinatorOut(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	bad := arbiterFor(p.url, p.keys.Sign)
	bad.Floor = func() (uint64, error) { return 1<<53 - 2, nil }
	lease, err := bad.Take(ctx, "x", time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := bad.Release(ctx, lease); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if epoch, err := p.leader.server.TakeRole(ctx); err != nil || epoch > 100 {
			t.Fatalf("the coordinator back: epoch %d, %v", epoch, err)
		}
	}
	p.leader.renewsNow(t)
}

// Account 1 is taken back from a successor that stands in at that moment, and
// stays one for account 2. What it still renews of account 1 is not deleted.
func TestAnAccountTakenBackFromASuccessorStandingInIsNotLost(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.names(t, firstSuccessor, 1, 2)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.names(t, firstSuccessor, 2) // the arbiter was not told
	p.renewsAsSuccessor(ctx, p.successor)
	p.comesBack(t)
	p.copied(t)
	p.notLost(t, 1, p.leader, p.successor)
	p.names(t, firstSuccessor, 1, 2)
	p.copied(t)
	if !p.works(t, p.leader.account(t, 1)) {
		t.Error("named again for account 1, its login was not taken")
	}
	p.noReuse(t)
}

// The coordinator sends the old login it has, marked as old. The successor that
// once made the newer one, and lost it, does not call the old one its own.
func TestASuccessorDoesNotClaimAnOldLoginItWasSent(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	other := p.second(t, 1)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	other.copied(t) // the second one has the current login, and goes off
	p.successor.server.lease.Store(nil)
	if err := p.standby.forget(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.successor.arbiter.Release(ctx, Lease{Epoch: p.successor.server.epoch.Load()}); err != nil {
		t.Fatal(err)
	}
	p.leader.up.Store(true)
	p.leader.server.named = nil
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	p.leader.server.CheckOnce(ctx)
	for range 2 {
		p.copied(t)
	}
	for name, m := range map[string]*machine{"coordinator": p.leader, "successor": p.successor} {
		if got := m.account(t, 1).Copy; !got.IsBehind() {
			t.Errorf("the %s takes the old login for the current one: %+v", name, got)
		}
	}
	p.leader.server.CheckOnce(ctx)
	p.noReuse(t)
	other.copied(t)
	if !p.works(t, p.leader.account(t, 1)) {
		t.Error("the second successor's login was not taken")
	}
}

// SlowUpstream answers a renewal after a while, and like the provider it has
// spent the token whether or not anybody still listens.
type SlowUpstream struct {
	*SingleUseUpstream
	slow time.Duration
}

func (u *SlowUpstream) Renew(ctx context.Context, token string) (refresh.Grant, error) {
	grant, err := u.SingleUseUpstream.Renew(context.WithoutCancel(ctx), token)
	select {
	case <-ctx.Done():
		return refresh.Grant{}, ctx.Err()
	case <-time.After(u.slow):
		return grant, err
	}
}

// A member that stops waiting for its badge does not take the account with it.
func TestAMemberThatHangsUpDoesNotLoseTheAccount(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.server.Keyring.Renewal.Renewer = &SlowUpstream{p.upstream, 300 * time.Millisecond}
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	p.leader.server.refreshBaton(ctx, p.clock.Now())
	calls := p.upstream.Calls
	hasty, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	direct := *p.member
	direct.BaseURL = p.leader.http.URL
	if _, err := direct.Badges(hasty); err == nil {
		t.Fatal("the member did not hang up")
	}
	for deadline := time.Now().Add(5 * time.Second); p.upstream.count() == calls && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if !p.leader.server.Keyring.Renewal.Settle(5 * time.Second) {
		t.Fatal("the renewal never ended")
	}
	p.notLost(t, 1, p.leader, p.successor)
	p.leader.server.CheckOnce(ctx)
	p.noReuse(t)
}

func (u *SingleUseUpstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.Calls
}

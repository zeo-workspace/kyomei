package coordinator

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The ways an account could be lost with a copy of its login out, one test
// each (independent review, 2026-12-24). What they share: a login is this
// vault's alone only once a renewal was announced to the arbiter, and not when
// the last successor is taken off the list.

const (
	firstSuccessor  = "aaaaaaaa0001"
	secondSuccessor = "aaaaaaaa0003"
)

// names makes id a successor for accounts, in the coordinator's vault alone.
func (p *pair) names(t *testing.T, id string, accounts ...int) {
	t.Helper()
	p.leader.update(t, func(st *vault.State) error {
		st.FindMember(id).Accounts = []int{1, 2}
		_, _, err := st.SetSuccessor(id, accounts)

		return err
	})
}

// renewsAsSuccessor moves the clock until the logins are due, and has the
// machine standing in look after them.
func (p *pair) renewsAsSuccessor(ctx context.Context, m *machine) {
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	m.server.refreshBaton(ctx, p.clock.Now())
	m.server.CheckOnce(ctx)
}

// second adds another successor, for accounts, with a copy of its own.
func (p *pair) second(t *testing.T, accounts ...int) *pair {
	t.Helper()
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		t.Fatal(err)
	}
	p.leader.update(t, func(st *vault.State) error {
		st.Members = append(st.Members, approved(secondSuccessor, keys, accounts, nil))
		_, _, err := st.SetSuccessor(secondSuccessor, accounts)

		return err
	})
	p.leader.server.CheckOnce(context.Background())
	m := newMachine(t, secondSuccessor, p.url, keys.Sign, p.clock, p.upstream)
	m.server.AnswerKey = keys.Sign
	m.open(t)
	holder, tunnel := *p.standby.Holder, *p.standby.Tunnel
	holder.MemberID, holder.Keys = secondSuccessor, keys
	tunnel.BaseURL, tunnel.CoordinatorPub = m.http.URL, keys.SignPublic()
	other := &pair{clock: p.clock, upstream: p.upstream, url: p.url, leader: p.leader, successor: m, keys: keys, member: p.member}
	other.standby = &Standby{Server: m.server, Holder: &holder, Tunnel: &tunnel, After: 10 * time.Minute, Every: 5 * time.Millisecond}
	other.copied(t)

	return other
}

// Account 1 is taken back from a successor that is asleep, and renewed. The
// arbiter heard of it, so the successor does not use its old copy later.
func TestACopyTakenBackFromASleepingSuccessorIsEnded(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.names(t, firstSuccessor, 1, 2)
	p.copied(t)

	p.names(t, firstSuccessor, 2)
	if got := p.leader.account(t, 1).Copy; !got.Open() {
		t.Fatalf("taking it back alone made the copy %+v: the arbiter was not told anything", got)
	}
	before := p.upstream.Calls
	p.leader.server.CheckOnce(ctx)
	if p.upstream.Calls != before+1 || !p.leader.account(t, 1).Copy.Alone() {
		t.Fatalf("%d renewals, copy %+v; want one, and the account this vault's alone", p.upstream.Calls-before, p.leader.account(t, 1).Copy)
	}
	p.leader.server.CheckOnce(ctx)
	if p.upstream.Calls != before+1 {
		t.Error("a copy that is ended was ended again")
	}

	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	if !p.successor.account(t, 1).Copy.IsBehind() || p.successor.account(t, 2).Copy.IsBehind() {
		t.Errorf("the successor's copies: %+v and %+v; want only the first behind", p.successor.account(t, 1).Copy, p.successor.account(t, 2).Copy)
	}
	p.noReuse(t)
}

// A successor standing in knows the members of its own accounts and no others.
// That it does not know somebody says nothing about them.
func TestASuccessorsIgnoranceEndsNobodysService(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	other := p.second(t, 2)
	p.copied(t)
	outsider := *p.member
	p.leader.update(t, func(st *vault.State) error {
		st.FindMember(outsider.MemberID).Accounts = []int{2}

		return nil
	})
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)

	for range 2 {
		if _, err := other.standby.follow(ctx); err != nil {
			t.Fatalf("the second successor, unknown to the first: %v", err)
		}
	}
	if n := len(other.successor.read(t).Accounts); n != 1 {
		t.Errorf("the second successor holds %d logins, want its one", n)
	}
	var refused *mesh.AnswerError
	if _, err := outsider.Badges(ctx); errors.Is(err, mesh.ErrRefused) || !errors.As(err, &refused) || refused.Code != mesh.CodeStandingBy {
		t.Errorf("a member of another account asking the successor: %v, want standing-by", err)
	}
}

// The copies go on the coordinator's word alone, whatever a successor says.
func TestOnlyTheCoordinatorTakesTheCopiesAway(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	key, err := p.leader.read(t).EnsureCoordinatorKey()
	if err != nil {
		t.Fatal(err)
	}
	fellow := newKey(t)
	var signer ed25519.PrivateKey
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := []byte(`{"error":{"code":"not-a-successor","message":"this member is not a successor"}}`)
		w.Header().Set(mesh.ProtocolHeader, "2")
		mesh.SetDelegation(w.Header(), mesh.Delegate(key, pub(fellow), p.clock.Now().Add(time.Hour)))
		mesh.SignAnswer(w.Header(), signer, http.StatusForbidden, r.Header.Get(mesh.NonceHeader), body)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(body)
	}))
	defer ts.Close()
	p.standby.Holder.BaseURL = ts.URL

	signer = fellow
	if _, err := p.standby.follow(ctx); err != nil || len(p.successor.read(t).Accounts) != 1 {
		t.Fatalf("on another successor's word: %v, %d logins left; want it to keep its one", err, len(p.successor.read(t).Accounts))
	}
	signer = key
	if _, err := p.standby.follow(ctx); !errors.Is(err, ErrNotSuccessor) || len(p.successor.read(t).Accounts) != 0 {
		t.Errorf("on the coordinator's word: %v, %d logins left; want none", err, len(p.successor.read(t).Accounts))
	}
}

// Being a successor for one account gives no say in another, neither to the
// coordinator coming back nor to a fellow successor.
func TestASuccessorHasNoSayInAccountsItWasNotGiven(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	other := p.second(t, 1, 2)
	p.copied(t)
	leaders, others := refreshOf(t, p.leader.account(t, 2)), refreshOf(t, other.successor.account(t, 2))

	planted := p.upstream.account(t, 2, 8*time.Hour)
	planted.Number, planted.Copy = 2, vault.CopyState{Version: 99}
	p.leader.vanish(t)
	p.takesOver(t)
	p.successor.update(t, func(st *vault.State) error {
		st.Accounts = append(st.Accounts, planted)
		for i := range st.Members {
			if st.Members[i].ID == secondSuccessor || st.Members[i].ID == mesh.LeaderID {
				st.Members[i].Successor = []int{1, 2}
			}
		}

		return nil
	})
	other.copied(t)
	if refreshOf(t, other.successor.account(t, 2)) != others {
		t.Error("a successor took account 2 from one that was never given it")
	}

	p.leader.up.Store(true)
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); err != nil {
		t.Fatal(err)
	}
	if refreshOf(t, p.leader.account(t, 2)) != leaders {
		t.Error("the coordinator took account 2 from a successor for account 1")
	}
}

// Two renewals there, the second announced and never recorded: what the
// successor has is under the first one's version, the arbiter names the second.
func TestASecondRenewalAnnouncedAndNeverRecordedDoesNotLockTheAccount(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	own := p.successor.account(t, 1)
	if _, err := p.successor.arbiter.Announce(ctx, p.successor.server.lease.Load().Epoch, own.CopyID(), own.Copy); err != nil {
		t.Fatal(err)
	}
	p.successor.vanish(t)
	p.leader.up.Store(true)
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	p.copied(t)
	if got := p.leader.account(t, 1); got.Copy.IsBehind() || refreshOf(t, got) != refreshOf(t, own) {
		t.Fatalf("the account stays locked: %+v", got.Copy)
	}
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Errorf("renewing afterwards: %v", err)
	}
	p.noReuse(t)
}

// A renewal that failed was announced all the same. A successor that does not
// hear of the new version could not stand in for that account.
func TestAFailedRenewalReachesTheSuccessorsCopy(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	_, resp, err := p.standby.Holder.Succession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.upstream.Fail = errors.New("the network went away")
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err == nil {
		t.Fatal("the renewal did not fail")
	}
	waited, err := p.standby.Holder.Wait(ctx, resp.Version)
	if err != nil || !waited.Changed {
		t.Fatalf("waiting for a new copy: %+v, %v; want to be told", waited, err)
	}
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	if got := p.successor.account(t, 1); got.Copy.IsBehind() || got.LastRenewedAt == nil {
		t.Errorf("the successor could not renew: %+v", got.Copy)
	}
	p.noReuse(t)
}

// The successor was removed while kyomeid was stopped, so nothing was renewed.
// Without its arbiter kyomeid does not start: the copy is still out there.
func TestAnOpenCopyKeepsTheCoordinatorWithItsArbiter(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.names(t, firstSuccessor)
	alone := &Server{Keyring: p.leader.server.Keyring, Now: p.clock.Now, Log: p.leader.server.Log, Holder: "leader"}
	if _, err := alone.TakeRole(ctx); !errors.Is(err, ErrNeedsArbiter) {
		t.Fatalf("starting without the arbiter: %v, want ErrNeedsArbiter", err)
	}
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	p.leader.server.CheckOnce(ctx)
	if open := p.leader.read(t).OpenCopies(); len(open) != 0 {
		t.Fatalf("copies %v are still open after a check with the baton", open)
	}
	if _, err := alone.TakeRole(ctx); err != nil {
		t.Fatalf("starting without the arbiter once every copy is ended: %v", err)
	}
	if p.leader.read(t).Arbiter != "" {
		t.Error("the vault still names an arbiter it no longer uses")
	}
}

// The permission to stand in runs out in the middle of a long turn.
func TestASuccessorStepsDownWhenItsPermissionEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	p.clock.Advance(mesh.DelegationLife)
	p.successor.server.refreshBaton(ctx, p.clock.Now())

	// The coordinator back at that moment still gets everything: it asks one
	// of its own successors, and needs no permission to believe it.
	p.leader.up.Store(true)
	copied := refreshOf(t, p.successor.account(t, 1))
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); err != nil {
		t.Fatalf("taking everything back after the permission ended: %v", err)
	}
	if refreshOf(t, p.leader.account(t, 1)) != copied {
		t.Error("the coordinator is back without the login the successor renewed")
	}

	if _, err := p.successor.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	p.standby.standIn(ctx)
	if ctx.Err() != nil {
		t.Fatal("it went on standing in without a permission")
	}
	if !p.standby.nobodyHolds(context.Background()) {
		t.Error("it stepped down and the arbiter still names it")
	}
}

// Only its own successors: a permission given to a member that is none any
// more does not make it one.
func TestAReturningCoordinatorListensOnlyToItsSuccessors(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	before := refreshOf(t, p.leader.account(t, 1))
	p.leader.update(t, func(st *vault.State) error {
		st.FindMember(firstSuccessor).Successor = nil

		return nil
	})
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); !errors.Is(err, mesh.ErrNotTheCoordinator) {
		t.Errorf("a former successor's copy: %v, want ErrNotTheCoordinator", err)
	}
	if refreshOf(t, p.leader.account(t, 1)) != before {
		t.Error("the login of a former successor was taken")
	}
}

// A successor that was removed while the arbiter did not answer still holds
// the baton when the coordinator returns: it is put out, not waited for.
func TestAReturningCoordinatorPutsOutARemovedSuccessor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.names(t, firstSuccessor)
	p.leader.up.Store(true)
	p.leader.server.named = nil // a kyomeid that just started
	if _, err := p.leader.server.TakeRoleBack(ctx, p.reclaimer(t), 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	p.leader.server.CheckOnce(ctx)
	if open := p.leader.read(t).OpenCopies(); len(open) != 0 {
		t.Errorf("copies %v are still open", open)
	}
	p.noReuse(t)
}

// The redactor lets no list through, so an event that says which accounts it
// is about has to say it as text.
func TestASuccessionEventNamesItsAccounts(t *testing.T) {
	var out bytes.Buffer
	events := observability.NewEmitter(&out, slog.LevelDebug)
	events.Emit(context.Background(), observability.EventSuccession, slog.String("outcome", "reclaimed"), AccountsAttr([]int{1, 12}))
	if !strings.Contains(out.String(), `"accounts":"1 12"`) {
		t.Errorf("logged %s", out.String())
	}
}

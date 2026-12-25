package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The whole of A3 (docs/TEAM-MEMBER-PROPOSAL.md §10.7): the coordinator goes,
// a successor renews in its place, the coordinator comes back. Every refresh
// token is used once.
func TestASuccessorRenewsInTheCoordinatorsAbsenceAndGivesEverythingBack(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	if got, want := refreshOf(t, p.successor.account(t, 1)), refreshOf(t, p.leader.account(t, 1)); got != want {
		t.Fatal("the successor's copy is not the coordinator's login")
	}
	if n := len(p.successor.read(t).Accounts); n != 1 {
		t.Fatalf("the successor holds %d accounts, want only the one it is a successor for", n)
	}
	first, err := p.member.Badges(ctx)
	if err != nil {
		t.Fatal(err)
	}

	p.leader.vanish(t)
	p.takesOver(t)
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	p.successor.server.refreshBaton(ctx, p.clock.Now())
	p.successor.server.CheckOnce(ctx)
	if p.upstream.Calls != 1 {
		t.Fatalf("%d renewals after the successor's check, want 1", p.upstream.Calls)
	}

	during, err := p.member.Badges(ctx)
	if err != nil {
		t.Fatalf("a pinned member through the arbiter, with the successor standing in: %v", err)
	}
	if during.Epoch <= first.Epoch {
		t.Errorf("the successor serves epoch %d, the coordinator served %d", during.Epoch, first.Epoch)
	}
	if len(during.Badges) != 1 || during.Badges[0].Account != 1 {
		t.Fatalf("badges from the successor = %+v; want account 1 alone", during.Badges)
	}

	// The coordinator wakes up believing in its lease, and tries to renew.
	p.leader.update(t, func(st *vault.State) error {
		st.Baton = &vault.Baton{Holder: "leader", ExpiresAt: p.clock.Now().Add(time.Hour)}

		return nil
	})
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", time.Hour); !errors.Is(err, refresh.ErrNotRenewable) {
		t.Fatalf("the coordinator's renewal while another holds the baton: err = %v, want ErrNotRenewable", err)
	}
	p.noReuse(t)

	p.leader.up.Store(true)
	if _, err := p.leader.server.TakeRole(ctx); !errors.Is(err, ErrBatonHeld) {
		t.Fatalf("taking the baton from the successor: %v, want ErrBatonHeld", err)
	}
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); err != nil {
		t.Fatal(err)
	}
	if got, want := refreshOf(t, p.leader.account(t, 1)), refreshOf(t, p.successor.account(t, 1)); got != want {
		t.Error("the coordinator is back without the login the successor renewed")
	}
	epoch, err := p.leader.server.TakeRole(ctx)
	if err != nil || epoch <= during.Epoch {
		t.Fatalf("the coordinator back: epoch %d, %v; want above %d", epoch, err, during.Epoch)
	}
	if p.successor.server.lease.Load() != nil || p.successor.read(t).Baton != nil {
		t.Error("the successor still believes it holds the baton")
	}
	p.clock.Advance(8 * time.Hour)
	p.leader.server.refreshBaton(ctx, p.clock.Now())
	p.leader.server.CheckOnce(ctx)
	after, err := p.member.Badges(ctx)
	if err != nil || len(after.Badges) != 2 {
		t.Fatalf("badges with the coordinator back = %+v, %v", after, err)
	}
	p.noReuse(t)
}

func (p *pair) reclaimer(t *testing.T) *mesh.Client {
	t.Helper()
	client, err := mesh.NewClient(p.url)
	if err != nil {
		t.Fatal(err)
	}
	client.Now = p.clock.Now

	return client
}

// The coordinator comes back when nobody holds the baton any more: it learns
// from the arbiter that its login is an old one, uses it for nothing, and gets
// the current one as soon as the successor is back.
func TestACoordinatorBackBeforeItsSuccessorWaitsForTheNewLogin(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	p.successor.server.refreshBaton(ctx, p.clock.Now())
	p.successor.server.CheckOnce(ctx)
	p.successor.vanish(t)

	p.leader.up.Store(true)
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	if !p.leader.account(t, 1).Copy.IsBehind() {
		t.Fatal("the coordinator does not know that account 1 was renewed elsewhere")
	}
	p.leader.server.CheckOnce(ctx)
	badges, err := p.member.Badges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(badges.Unavailable) != 1 || badges.Unavailable[0] != (mesh.Unavailable{Account: 1, Code: "copy-behind"}) {
		t.Errorf("unavailable = %+v, want account 1 as copy-behind", badges.Unavailable)
	}
	p.noReuse(t)

	p.copied(t)
	if got, want := refreshOf(t, p.leader.account(t, 1)), refreshOf(t, p.successor.account(t, 1)); got != want {
		t.Fatal("the successor's return did not bring its login")
	}
	if badges, err = p.member.Badges(ctx); err != nil || len(badges.Badges) != 2 {
		t.Errorf("badges once the login arrived = %+v, %v", badges, err)
	}
	p.noReuse(t)
}

// A login typed in on the coordinator is newer than anything a successor has.
func TestANewLoginOutranksTheSuccessorsCopy(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	p.successor.server.refreshBaton(ctx, p.clock.Now())
	p.successor.server.CheckOnce(ctx)

	fresh := p.upstream.account(t, 1, 8*time.Hour)
	p.leader.update(t, func(st *vault.State) error {
		st.Upsert(fresh)

		return nil
	})
	p.leader.up.Store(true)
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	if refreshOf(t, p.leader.account(t, 1)) != refreshOf(t, fresh) {
		t.Fatal("the new login was replaced by the successor's copy")
	}
	p.copied(t)
	if refreshOf(t, p.successor.account(t, 1)) != refreshOf(t, fresh) {
		t.Error("the successor did not get the new login")
	}
	if v := p.leader.account(t, 1).Copy; v.Fresh || v.Version == 0 {
		t.Errorf("after the copy, the coordinator's version is %+v; want one the arbiter gave", v)
	}
}

// Between fetching the copies and asking for the baton the successor may have
// renewed once more: it then keeps the baton.
func TestASuccessorKeepsTheBatonUntilTheCoordinatorHasEveryLogin(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)

	key, err := p.leader.read(t).EnsureCoordinatorKey()
	if err != nil {
		t.Fatal(err)
	}
	client := p.reclaimer(t)
	client.MemberID, client.Keys, client.CoordinatorPub = mesh.LeaderID, mesh.MemberKeys{Sign: key}, mesh.PublicOf(key)
	id := p.successor.account(t, 1).CopyID()
	held := p.successor.account(t, 1).Copy.Version
	var refused *mesh.AnswerError
	if err := client.Handback(ctx, map[string]uint64{id: held - 1}); !errors.As(err, &refused) || refused.Code != mesh.CodeCopyBehind {
		t.Fatalf("handing back to a coordinator one login behind: err = %v, want copy-behind", err)
	}
	if p.successor.server.lease.Load() == nil {
		t.Fatal("the successor gave the baton to a coordinator without its latest login")
	}
	// Only the coordinator may ask.
	if err := p.member.Handback(ctx, map[string]uint64{id: held}); !errors.As(err, &refused) || refused.Code != mesh.CodeNotSuccessor {
		t.Errorf("a member asking for the baton: err = %v, want not-a-successor", err)
	}
	if err := client.Handback(ctx, map[string]uint64{id: held}); err != nil {
		t.Fatal(err)
	}
}

func TestAMemberThatIsNoSuccessorGetsNoCopy(t *testing.T) {
	p := newPair(t)
	var refused *mesh.AnswerError
	if _, _, err := p.member.Succession(context.Background()); !errors.As(err, &refused) || refused.Code != mesh.CodeNotSuccessor {
		t.Fatalf("a plain member asking for a copy: err = %v, want not-a-successor", err)
	}
}

// Nothing between the two machines reads a token: not the arbiter's route, not
// the tunnels.
func TestACopyCrossesTheWireSealed(t *testing.T) {
	p := newPair(t)
	var wire strings.Builder
	inner := http.DefaultTransport
	p.standby.Holder.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		resp, err := inner.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		wire.Write(body)
		resp.Body = io.NopCloser(strings.NewReader(string(body)))

		return resp, err
	})}
	p.copied(t)
	if wire.Len() == 0 {
		t.Fatal("nothing was recorded")
	}
	for _, secret := range []string{"sk-ant-", "example.invalid", "acct-1"} {
		if strings.Contains(wire.String(), secret) {
			t.Errorf("%q crossed the wire in clear", secret)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// An offer is taken only for the version the arbiter named.
func TestAnOfferTheArbiterDidNotAnnounceIsLeft(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	before := refreshOf(t, p.leader.account(t, 1))
	_, resp, err := p.standby.Holder.Succession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	invented := copyOf(p.successor.account(t, 1))
	invented.Version += 5
	invented.OAuth = p.upstream.account(t, 1, 8*time.Hour).OAuth
	taken, err := p.standby.Holder.Offer(ctx, resp.OfferKey, mesh.SuccessionCopy{Accounts: []mesh.AccountCopy{invented}})
	if err != nil || taken != 0 {
		t.Errorf("an invented version: taken = %d, %v; want none", taken, err)
	}
	if refreshOf(t, p.leader.account(t, 1)) != before {
		t.Error("the coordinator's login was replaced")
	}
}

func TestACoordinatorWithSuccessorsRefusesToStartWithoutItsArbiter(t *testing.T) {
	p := newPair(t)
	s := *p.leader
	alone := &Server{Keyring: s.server.Keyring, Now: p.clock.Now, Log: s.server.Log, Holder: "leader"}
	if _, err := alone.TakeRole(context.Background()); !errors.Is(err, ErrNeedsArbiter) {
		t.Fatalf("TakeRole without the arbiter: %v, want ErrNeedsArbiter", err)
	}
}

// Before it stands in, a successor serves nobody and says so with its own
// signature: that is what it looks for through its tunnel.
func TestAWaitingSuccessorServesNobody(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	direct := *p.member
	direct.BaseURL = p.successor.http.URL
	var refused *mesh.AnswerError
	if _, err := direct.Badges(ctx); !errors.As(err, &refused) || refused.Code != mesh.CodeStandingBy {
		t.Fatalf("badges from a waiting successor: err = %v, want standing-by", err)
	}
	probe, err := p.standby.Tunnel.Probe(ctx)
	if err != nil || probe.Holding {
		t.Errorf("its own probe = %+v, %v; want an answer that it holds nothing", probe, err)
	}
	p.leader.vanish(t)
	p.takesOver(t)
	if probe, err = p.standby.Tunnel.Probe(ctx); err != nil || !probe.Holding {
		t.Errorf("its own probe while standing in = %+v, %v", probe, err)
	}
	if _, err := p.member.Join(ctx, "bea"); !errors.As(err, &refused) || refused.Code != mesh.CodeStandingBy {
		t.Errorf("a join at a successor: err = %v, want standing-by", err)
	}
}

// A renewal the gate refuses is not a reason to stop serving a login that
// still has hours.
func TestABadgeIsStillServedWhileTheArbiterIsAway(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.clock.Advance(7*time.Hour + 15*time.Minute)
	p.leader.server.refreshBaton(ctx, p.clock.Now())
	p.leader.server.Keyring.Renewal.Gate = func(context.Context, *vault.State, *vault.Account) error { return ErrNoBaton }
	resp, err := p.member.Badges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Badges) != 2 {
		t.Fatalf("badges with 45 minutes left and no renewal possible = %+v, unavailable %+v", resp.Badges, resp.Unavailable)
	}
}

func TestADelegationIsOnlyTheCoordinatorsToGive(t *testing.T) {
	now := time.Now()
	leader, successor, stranger := newKey(t), newKey(t), newKey(t)
	good := mesh.Delegate(leader, pub(successor), now.Add(time.Hour))
	if !good.Valid(pub(leader), now) {
		t.Error("the coordinator's delegation is refused")
	}
	if good.Valid(pub(leader), now.Add(2*time.Hour)) {
		t.Error("an expired delegation is accepted")
	}
	if mesh.Delegate(stranger, pub(successor), now.Add(time.Hour)).Valid(pub(leader), now) {
		t.Error("a delegation signed by a stranger is accepted")
	}
	longer := good
	longer.NotAfter = now.Add(100 * time.Hour)
	if longer.Valid(pub(leader), now) {
		t.Error("a delegation whose end was moved is accepted")
	}
	other := good
	other.Key = pub(stranger)
	if other.Valid(pub(leader), now) {
		t.Error("a delegation for one key is accepted for another")
	}
}

// A member refuses a successor whose permission ended, and an answer signed by
// a key that merely shows somebody else's delegation.
func TestAMemberRefusesAnAnswerItsCoordinatorDidNotDelegate(t *testing.T) {
	ctx := context.Background()
	leader, successor, thief := newKey(t), newKey(t), newKey(t)
	now := time.Now()
	answer := func(d mesh.Delegation, signer []byte) *mesh.Client {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := json.Marshal(mesh.BadgesResponse{Epoch: 3})
			w.Header().Set(mesh.ProtocolHeader, "2")
			mesh.SetDelegation(w.Header(), d)
			mesh.SignAnswer(w.Header(), signer, http.StatusOK, r.Header.Get(mesh.NonceHeader), body)
			_, _ = w.Write(body)
		}))
		t.Cleanup(ts.Close)
		c := memberOf(t, ts.URL)
		c.MemberID, c.CoordinatorPub, c.Now = "aaaaaaaa0009", pub(leader), func() time.Time { return now }

		return c
	}
	delegated := mesh.Delegate(leader, pub(successor), now.Add(time.Hour))
	if _, err := answer(delegated, successor).Badges(ctx); err != nil {
		t.Errorf("a delegated successor's answer: %v", err)
	}
	if _, err := answer(delegated, thief).Badges(ctx); !errors.Is(err, mesh.ErrNotTheCoordinator) {
		t.Errorf("another key showing the delegation: err = %v, want ErrNotTheCoordinator", err)
	}
	expired := mesh.Delegate(leader, pub(successor), now.Add(-time.Minute))
	if _, err := answer(expired, successor).Badges(ctx); !errors.Is(err, mesh.ErrNotTheCoordinator) {
		t.Errorf("an expired delegation: err = %v, want ErrNotTheCoordinator", err)
	}
}

// The local badges of an account that a successor renewed carry a revoked
// token: the coordinator rewrites them the moment it has the new login.
func TestAReturningCoordinatorRewritesItsOwnFolders(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	dir := t.TempDir()
	if _, err := p.leader.server.Keyring.Deliver(ctx, "1", dir); err != nil {
		t.Fatal(err)
	}
	p.copied(t)
	p.leader.vanish(t)
	p.takesOver(t)
	p.clock.Advance(7*time.Hour + 30*time.Minute)
	p.successor.server.refreshBaton(ctx, p.clock.Now())
	p.successor.server.CheckOnce(ctx)
	p.leader.up.Store(true)
	if err := p.leader.server.Reclaim(ctx, p.reclaimer(t)); err != nil {
		t.Fatal(err)
	}
	want, err := credential.ReadTokens(p.successor.account(t, 1).OAuth)
	if err != nil {
		t.Fatal(err)
	}
	if got := badgeTokens(t, dir); got.AccessToken != want.AccessToken || got.RefreshToken != "" {
		t.Error("the folder was not given a badge of the renewed login")
	}
}

// A lease given back while the arbiter was being asked to extend it stays
// given back: the answer comes too late to count.
func TestABatonGivenBackDuringARefreshStaysGivenBack(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	server := p.leader.server
	p.leader.arbiter.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(r)
		if strings.HasSuffix(r.URL.Path, "/refresh") {
			server.lease.Store(nil)
			p.leader.update(t, func(st *vault.State) error {
				st.Baton = nil

				return nil
			})
		}

		return resp, err
	})}
	server.refreshBaton(ctx, p.clock.Now())
	if server.lease.Load() != nil || p.leader.read(t).Baton != nil {
		t.Error("a late answer gave the baton back to this machine")
	}
}

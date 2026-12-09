package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

// FlakyBaton stands in for an arbiter that stops answering: a leader whose
// link to it dropped.
type FlakyBaton struct {
	Baton
	failRefresh bool
}

func (b *FlakyBaton) Refresh(ctx context.Context, lease Lease, ttl time.Duration, now time.Time) (Lease, error) {
	if b.failRefresh {
		return Lease{}, errors.New("the arbiter does not answer")
	}

	return b.Baton.Refresh(ctx, lease, ttl, now)
}

// batonRig is a coordinator on a clock the test moves, with account 1 good
// for hours and account 2 due for renewal, both assigned to a member.
type batonRig struct {
	*served
	clock time.Time
	flaky *FlakyBaton
}

func newBatonRig(t *testing.T) *batonRig {
	t.Helper()
	s := newServed(t)
	r := &batonRig{served: s, clock: testNow}
	// A second account, 20 minutes from expiry: under the one-hour reissue
	// threshold, so every check that may renew renews it.
	short, _ := json.Marshal(map[string]any{
		"accessToken": token("sk-ant-oat01-", "s"), "refreshToken": token("sk-ant-ort01-", "s"),
		"expiresAt": testNow.Add(20 * time.Minute).UnixMilli(), "scopes": []string{"user:inference"},
	})
	if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-short", OAuth: short})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.approve(t, 1, 2)
	// newServed took the role as the default holder; give that baton back so
	// the rig's own holder takes a free one.
	if err := s.server.ReleaseBaton(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.flaky = &FlakyBaton{Baton: &VaultBaton{Store: s.f.keyring.Store}}
	s.server.Baton, s.server.Holder, s.server.LeaseFor = r.flaky, "leader", 2*time.Minute
	s.server.Now = func() time.Time { return r.clock }
	if _, err := s.server.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}

	return r
}

func (r *batonRig) renewals() int32 { return r.f.renewer.calls.Load() }

func TestTheBatonIsTakenWithTheRoleAndRefreshedByEachCheck(t *testing.T) {
	r := newBatonRig(t)
	state, _ := r.f.keyring.Store.Read()
	if state.Baton == nil || state.Baton.Holder != "leader" || !state.Baton.ExpiresAt.Equal(testNow.Add(2*time.Minute)) {
		t.Fatalf("baton after taking the role = %+v", state.Baton)
	}
	r.clock = testNow.Add(time.Minute)
	r.server.CheckOnce(context.Background())
	if state, _ = r.f.keyring.Store.Read(); !state.Baton.ExpiresAt.Equal(testNow.Add(3 * time.Minute)) {
		t.Errorf("baton after a check = %+v, want it refreshed to a minute later", state.Baton)
	}
	// With the baton in hand the check renews what is due.
	if r.renewals() != 1 {
		t.Errorf("a check holding the baton made %d renewal(s), want account 2's one", r.renewals())
	}
}

// The gate of A1, and the property everything in section 10 rests on: two
// renewers never overlap because a holder that cannot refresh its lease
// stops renewing BEFORE the lease ends, not when someone else notices.
func TestAHolderThatCannotRefreshStopsRenewingBeforeItsLeaseEnds(t *testing.T) {
	r := newBatonRig(t)
	r.flaky.failRefresh = true

	// 100 s in: the lease still has 20 s, and that is already too little.
	r.clock = testNow.Add(100 * time.Second)
	r.server.CheckOnce(context.Background())
	if r.renewals() != 0 {
		t.Fatalf("the holder renewed %d time(s) with 20 s of lease left and no way to refresh it", r.renewals())
	}
	state, _ := r.f.keyring.Store.Read()
	member := *state.FindMember(r.member.MemberID)
	// A member asking meanwhile gets what needs no renewal, and a reason for
	// what does -- never a renewal slipped in through the request path.
	if _, code := r.server.sealOne(context.Background(), member, 1, 1); code != "" {
		t.Errorf("account 1, good for hours, was refused without the baton: %s", code)
	}
	if _, code := r.server.sealOne(context.Background(), member, 2, 1); code != "not-renewing" {
		t.Errorf("account 2, due for renewal, answered %q without the baton, want not-renewing", code)
	}
	if r.renewals() != 0 {
		t.Fatalf("a member's request renewed %d time(s) without the baton", r.renewals())
	}

	// The link comes back: the lease is refreshed and renewing resumes.
	r.flaky.failRefresh = false
	r.clock = testNow.Add(110 * time.Second)
	r.server.CheckOnce(context.Background())
	if r.renewals() != 1 {
		t.Errorf("after the baton was refreshed again: %d renewal(s), want 1", r.renewals())
	}
}

// Well inside its lease, a holder keeps renewing through a failed refresh:
// one missed beat is not a reason to stop.
func TestAHolderWithLeaseToSpareKeepsRenewingThroughAFailedRefresh(t *testing.T) {
	r := newBatonRig(t)
	r.flaky.failRefresh = true
	r.clock = testNow.Add(30 * time.Second)
	r.server.CheckOnce(context.Background())
	if r.renewals() != 1 {
		t.Errorf("%d renewal(s) with 90 s of lease left, want 1", r.renewals())
	}
}

func TestOnlyOneCoordinatorHoldsTheBaton(t *testing.T) {
	r := newBatonRig(t)
	other := &Server{
		Keyring: r.f.keyring, Now: func() time.Time { return r.clock }, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Baton: &VaultBaton{Store: r.f.keyring.Store}, Holder: "another-machine", LeaseFor: 2 * time.Minute,
	}
	// While the leader's lease lives, nobody else takes the role.
	if _, err := other.TakeRole(context.Background()); !errors.Is(err, ErrBatonHeld) {
		t.Fatalf("a second coordinator taking a held baton: err = %v, want ErrBatonHeld", err)
	}
	if state, _ := r.f.keyring.Store.Read(); state.Epoch != 2 {
		t.Errorf("a refused take advanced the epoch to %d", state.Epoch)
	}

	// The leader goes silent; its lease runs out; the other takes over under
	// a higher epoch, which every member accepts and the old one cannot match.
	r.clock = testNow.Add(3 * time.Minute)
	epoch, err := other.TakeRole(context.Background())
	if err != nil || epoch != 3 {
		t.Fatalf("taking a baton whose lease ran out: epoch %d, %v", epoch, err)
	}
	// The old leader wakes up: it has lost the baton, says so, and renews nothing.
	r.server.CheckOnce(context.Background())
	select {
	case <-r.server.Lost():
	default:
		t.Error("the old holder did not notice it lost the baton")
	}
	if r.renewals() != 0 {
		t.Errorf("the old holder renewed %d time(s) after losing the baton", r.renewals())
	}
}

// A coordinator that crashed and restarted is the same holder: it takes its
// own baton back at once instead of waiting out its own lease.
func TestTheSameHolderTakesItsBatonBackAtOnce(t *testing.T) {
	r := newBatonRig(t)
	restarted := &Server{
		Keyring: r.f.keyring, Now: func() time.Time { return r.clock }, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Baton: &VaultBaton{Store: r.f.keyring.Store}, Holder: "leader", LeaseFor: 2 * time.Minute,
	}
	if epoch, err := restarted.TakeRole(context.Background()); err != nil || epoch != 3 {
		t.Errorf("the same holder taking its baton back: epoch %d, %v", epoch, err)
	}
}

// A backup is restored on another machine: it must not carry a lease that
// machine never took.
func TestABackupCarriesNoBaton(t *testing.T) {
	r := newBatonRig(t)
	state, _ := r.f.keyring.Store.Read()
	fresh := &vault.State{}
	if _, _, err := fresh.RestoreBackup(state.Backup(testNow)); err != nil {
		t.Fatal(err)
	}
	if fresh.Baton != nil {
		t.Errorf("a restored vault holds a baton: %+v", fresh.Baton)
	}
}

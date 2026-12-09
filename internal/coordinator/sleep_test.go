package coordinator

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/vault"
)

// FakeSleepGuard stands in for the logind lock.
type FakeSleepGuard struct {
	held     bool
	holds    []string
	releases int
	fail     error
}

func (g *FakeSleepGuard) Hold(why string) error {
	if g.fail != nil {
		return g.fail
	}
	g.held = true
	g.holds = append(g.holds, why)

	return nil
}

func (g *FakeSleepGuard) Release() error {
	g.held = false
	g.releases++

	return nil
}

// The machine must not suspend while someone depends on its renewals, and
// must be free to once nobody does.
func TestTheCoordinatorBlocksSleepOnlyWhileMembersHoldBadges(t *testing.T) {
	s := newServed(t)
	guard := &FakeSleepGuard{}
	s.server.Sleep = guard

	// ana is still pending: nobody holds a badge.
	s.server.CheckOnce(context.Background())
	if guard.held || len(guard.holds) != 0 {
		t.Fatalf("sleep blocked with no approved member: %+v", guard)
	}

	s.approve(t, 1)
	s.server.CheckOnce(context.Background())
	if !guard.held {
		t.Fatal("sleep not blocked while a member holds a badge")
	}
	if why := guard.holds[0]; !strings.Contains(why, "1 member") {
		t.Errorf("the reason %q does not say how many members depend on it", why)
	}

	if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		_, err := st.Revoke("ana")

		return err
	}); err != nil {
		t.Fatal(err)
	}
	s.server.CheckOnce(context.Background())
	if guard.held || guard.releases == 0 {
		t.Errorf("sleep still blocked after the last member was revoked: %+v", guard)
	}
}

// A lock logind refuses must not cost the members their renewals.
func TestARefusedSleepLockDoesNotStopTheRenewalCheck(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	s.server.Sleep = &FakeSleepGuard{fail: errors.New("Access denied")}
	s.server.CheckOnce(context.Background())
	if s.server.lastCheck.Load() == nil {
		t.Error("the check did not complete")
	}
}

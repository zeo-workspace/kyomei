package coordinator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// FakeTokenGate stands in for the usage endpoint by token: it answers status
// for the tokens in refused and a reading for any other.
type FakeTokenGate struct {
	refused map[string]int
	all     int
	onRead  func()
	tokens  []string
}

func (g *FakeTokenGate) Read(_ context.Context, accessToken string) (quota.Reading, error) {
	g.tokens = append(g.tokens, accessToken)
	if g.onRead != nil {
		hook := g.onRead
		g.onRead = nil
		hook()
	}
	if g.all != 0 {
		return quota.Reading{}, &quota.StatusError{Status: g.all}
	}
	if status := g.refused[accessToken]; status != 0 {
		return quota.Reading{}, &quota.StatusError{Status: status}
	}

	return quota.Reading{Windows: []quota.Window{{Name: quota.FiveHour, Percent: 5}}, ExtraState: quota.ExtraOff, ReadAt: testNow}, nil
}

func gateFixture(t *testing.T) (*fixture, *FakeTokenGate) {
	t.Helper()
	f, _ := quotaFixture(t, 8*time.Hour)
	gate := &FakeTokenGate{refused: map[string]int{}}
	f.keyring.Quota = gate

	return f, gate
}

func (f *fixture) paused(t *testing.T) bool {
	t.Helper()
	cache, err := f.keyring.QuotaStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	usage, _ := cache.Of(1)
	candidates, err := f.keyring.Candidates()
	if err != nil {
		t.Fatal(err)
	}
	if candidates[0].Eligible == usage.Paused() {
		t.Errorf("paused %v, but eligible %v for the automatic swap", usage.Paused(), candidates[0].Eligible)
	}

	return usage.Paused()
}

func (f *fixture) poll(t *testing.T) QuotaPolled {
	t.Helper()
	polled, err := f.keyring.PollQuota(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}

	return polled[0]
}

func TestARefusedOldTokenPausesNothing(t *testing.T) {
	f, gate := gateFixture(t)
	gate.refused[token("sk-ant-oat01-", "a")] = 401
	// Another process renews while the first read is on its way.
	gate.onRead = func() {
		if _, err := f.keyring.Renewal.EnsureFresh(context.Background(), "1", 24*time.Hour); err != nil {
			t.Fatal(err)
		}
	}

	if p := f.poll(t); p.Error != "" || f.paused(t) {
		t.Errorf("poll = %+v, paused %v", p, f.paused(t))
	}
	if n := f.renewer.calls.Load(); n != 1 || len(gate.tokens) != 2 {
		t.Errorf("%d renewals and %d reads; want the other process's one, and a second read", n, len(gate.tokens))
	}
}

// A token revoked at the provider, on a login that is still good.
func TestARefusedTokenIsRenewedBeforeAnythingIsPaused(t *testing.T) {
	f, gate := gateFixture(t)
	gate.refused[token("sk-ant-oat01-", "a")] = 401

	if p := f.poll(t); p.Error != "" || f.paused(t) || f.renewer.calls.Load() != 1 {
		t.Errorf("poll = %+v, paused %v, %d renewals", p, f.paused(t), f.renewer.calls.Load())
	}
}

func TestAnAccountRefusedWithANewTokenIsPausedUntilItReadsAgain(t *testing.T) {
	f, gate := gateFixture(t)
	gate.all = 401
	if p := f.poll(t); p.Error != "http-401" || !f.paused(t) {
		t.Fatalf("poll = %+v, paused %v", p, f.paused(t))
	}
	if f.poll(t); f.renewer.calls.Load() != 1 {
		t.Errorf("%d renewals: a paused account is not renewed for each read", f.renewer.calls.Load())
	}

	gate.all = 0
	if f.poll(t); f.paused(t) {
		t.Error("a read that succeeded did not resume the account")
	}
}

func TestOnlyA401Pauses(t *testing.T) {
	for _, status := range []int{403, 500} {
		f, gate := gateFixture(t)
		gate.all = status
		if f.poll(t); f.paused(t) || f.renewer.calls.Load() != 0 {
			t.Errorf("status %d: paused %v, %d renewals", status, f.paused(t), f.renewer.calls.Load())
		}
	}
}

type unreachableRenewer struct{}

func (unreachableRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	return refresh.Grant{}, errors.New("no network")
}

func TestARenewalThatFailsConfirmsNothing(t *testing.T) {
	f, gate := gateFixture(t)
	gate.all = 401
	f.keyring.Renewal.Renewer = unreachableRenewer{}
	if f.poll(t); f.paused(t) {
		t.Error("paused without a second refusal")
	}
}

func TestANewLoginEndsThePause(t *testing.T) {
	f, gate := gateFixture(t)
	gate.all = 401
	f.poll(t)
	if !f.paused(t) {
		t.Fatal("setup: not paused")
	}
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "again", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	if f.paused(t) {
		t.Error("still paused after a new login")
	}
}

func TestAutoSwapSkipsAPausedAccount(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	if err := rig.keyring.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.Refuse(2, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	results, err := rig.keyring.AutoSwap(context.Background())
	if err != nil || !results[0].Exhausted || results[0].Held != "" || rig.deliveredTo(t) != 1 {
		t.Errorf("results = %+v, %v", results, err)
	}
}

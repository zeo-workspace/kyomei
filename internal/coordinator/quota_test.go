package coordinator

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// FakeUsageEndpoint stands in for /api/oauth/usage: it answers each read with
// the next queued result and records the bearer it was handed.
type FakeUsageEndpoint struct {
	mu      sync.Mutex
	tokens  []string
	percent float64
	err     error
}

func (f *FakeUsageEndpoint) Read(_ context.Context, accessToken string) (quota.Reading, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, accessToken)
	if f.err != nil {
		return quota.Reading{}, f.err
	}

	return quota.Reading{Windows: []quota.Window{{Name: quota.FiveHour, Percent: f.percent}}, ExtraState: quota.ExtraOff, ReadAt: testNow}, nil
}

func (f *FakeUsageEndpoint) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.tokens)
}

func quotaFixture(t *testing.T, expiresIn time.Duration) (*fixture, *FakeUsageEndpoint) {
	t.Helper()
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "a", expiresIn), "a", false); err != nil {
		t.Fatal(err)
	}
	endpoint := &FakeUsageEndpoint{percent: 30}
	f.keyring.Quota = endpoint
	f.keyring.QuotaStore = &quota.Store{Path: filepath.Join(f.root, "state", "quota.json")}

	return f, endpoint
}

func TestPollQuotaReadsADueAccountOnceUntilItsIntervalPasses(t *testing.T) {
	f, endpoint := quotaFixture(t, 8*time.Hour)
	ctx := context.Background()

	polled, err := f.keyring.PollQuota(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(polled) != 1 || !polled[0].Read || endpoint.calls() != 1 {
		t.Fatalf("first poll = %+v, %d reads", polled, endpoint.calls())
	}
	cache, _ := f.keyring.QuotaStore.Read()
	if usage, ok := cache.Of(1); !ok || usage.Reading.Window(quota.FiveHour).Percent != 30 {
		t.Errorf("cache = %+v", cache)
	}

	polled, err = f.keyring.PollQuota(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if polled[0].Read || polled[0].Skipped != "not-due" || endpoint.calls() != 1 {
		t.Errorf("second poll = %+v, %d reads: an account is read once per interval", polled, endpoint.calls())
	}

	polled, _ = f.keyring.PollQuota(ctx, true)
	if !polled[0].Read || endpoint.calls() != 2 {
		t.Errorf("a forced poll = %+v, %d reads", polled, endpoint.calls())
	}
}

func TestAForcedPollStillWaitsOutA429(t *testing.T) {
	f, endpoint := quotaFixture(t, 8*time.Hour)
	ctx := context.Background()
	endpoint.err = &quota.RateLimitedError{}
	if _, err := f.keyring.PollQuota(ctx, false); err != nil {
		t.Fatal(err)
	}
	endpoint.err = nil

	polled, _ := f.keyring.PollQuota(ctx, true)
	if polled[0].Read || polled[0].Skipped != "backing-off" || endpoint.calls() != 1 {
		t.Errorf("forced poll after a 429 = %+v, %d reads", polled, endpoint.calls())
	}
}

func TestPollQuotaRenewsATokenAboutToExpireBeforeReading(t *testing.T) {
	f, endpoint := quotaFixture(t, 2*time.Minute)

	if _, err := f.keyring.PollQuota(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if f.renewer.calls.Load() != 1 {
		t.Fatalf("renewals = %d, want 1", f.renewer.calls.Load())
	}
	if got := endpoint.tokens[0]; got != token("sk-ant-oat01-", "l") {
		t.Errorf("the read used %q, not the renewed token", got[:16])
	}
}

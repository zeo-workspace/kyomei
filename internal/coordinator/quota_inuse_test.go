package coordinator

// An account with a Claude Code running on it is read every InUseInterval
// (2026-12-03): kyomei is then the only reader of its usage, the adapter
// reading kyomei's cache instead of asking the endpoint itself, so kyomei
// must keep that cache fresh -- and an account nobody uses keeps the slower
// base cadence, which spares the endpoint's hourly budget.

import (
	"context"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

func TestPollQuotaReadsAnAccountInUseEveryInUseInterval(t *testing.T) {
	for _, c := range []struct {
		name     string
		sessions []platform.ClaudeSession
		wantRead bool
	}{
		{"running", []platform.ClaudeSession{{PID: 9, ConfigDir: "/proj/claude/", WorkDir: "/proj"}}, true},
		{"idle", nil, false},
		{"running-elsewhere", []platform.ClaudeSession{{PID: 9, ConfigDir: "/other/claude"}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, endpoint := quotaFixture(t, 8*time.Hour)
			ctx := context.Background()
			if err := f.keyring.Store.Update(ctx, func(st *vault.State) error {
				st.RecordDelivery("/proj/claude", 1)

				return nil
			}); err != nil {
				t.Fatal(err)
			}
			f.keyring.Sessions = func() []platform.ClaudeSession { return c.sessions }
			now := testNow
			f.keyring.Renewal.Now = func() time.Time { return now }

			if _, err := f.keyring.PollQuota(ctx, false); err != nil || endpoint.calls() != 1 {
				t.Fatalf("first poll: %v, %d reads", err, endpoint.calls())
			}
			// Past the in-use interval, before the base one.
			now = testNow.Add(quota.InUseInterval + time.Second)
			polled, err := f.keyring.PollQuota(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			if polled[0].Read != c.wantRead {
				t.Errorf("poll at +%v = %+v, want read %v", quota.InUseInterval, polled[0], c.wantRead)
			}
		})
	}
}

func TestPollQuotaInUseStillWaitsOutA429(t *testing.T) {
	f, endpoint := quotaFixture(t, 8*time.Hour)
	ctx := context.Background()
	if err := f.keyring.Store.Update(ctx, func(st *vault.State) error {
		st.RecordDelivery("/proj/claude", 1)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.keyring.Sessions = func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 9, ConfigDir: "/proj/claude"}}
	}
	now := testNow
	f.keyring.Renewal.Now = func() time.Time { return now }
	endpoint.err = &quota.RateLimitedError{RetryAfter: time.Hour}
	if _, err := f.keyring.PollQuota(ctx, false); err != nil {
		t.Fatal(err)
	}
	now = testNow.Add(quota.InUseInterval + time.Second)
	polled, _ := f.keyring.PollQuota(ctx, false)
	if polled[0].Read || endpoint.calls() != 1 {
		t.Errorf("a 429 is waited out even in use: %+v, %d reads", polled[0], endpoint.calls())
	}
}

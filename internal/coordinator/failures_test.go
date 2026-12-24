package coordinator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/sensor"
)

// failureRig is account 1 delivered to a folder, read at testNow, with the
// folder's badge written at testNow and a clock the test moves.
func failureRig(t *testing.T) (*fixture, *FakeUsageEndpoint, string, *time.Time) {
	t.Helper()
	f, endpoint := quotaFixture(t, 8*time.Hour)
	ctx := context.Background()
	now := testNow
	f.keyring.Renewal.Now = func() time.Time { return now }
	dir := filepath.Join(f.root, "web", "claude")
	if _, err := f.keyring.Deliver(ctx, "1", dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, ".credentials.json"), testNow, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := f.keyring.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if endpoint.calls() != 1 {
		t.Fatalf("%d reads to begin with, want 1", endpoint.calls())
	}

	return f, endpoint, dir, &now
}

func fails(t *testing.T, dir, kind string, at time.Time) {
	t.Helper()
	input := `{"hook_event_name":"StopFailure","error":"` + kind + `"}`
	if err := sensor.RecordStopFailure(strings.NewReader(input), dir, at); err != nil {
		t.Fatal(err)
	}
}

func TestAReportedFailureReadsItsAccountOnTheNextTick(t *testing.T) {
	f, endpoint, dir, now := failureRig(t)
	*now = testNow.Add(70 * time.Second) // not due, whoever uses it
	if _, err := f.keyring.Tick(context.Background()); err != nil || endpoint.calls() != 1 {
		t.Fatalf("without a failure: %d reads, %v", endpoint.calls(), err)
	}
	fails(t, dir, sensor.RateLimit, *now)
	result, err := f.keyring.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (SessionFailure{Account: 1, ConfigDir: dir, Kind: sensor.RateLimit}); len(result.Failures) != 1 || result.Failures[0] != want {
		t.Errorf("failures = %+v, want %+v", result.Failures, want)
	}
	if endpoint.calls() != 2 {
		t.Errorf("%d reads, want 2", endpoint.calls())
	}

	// Failing in a loop, it is read again only after hurryGap.
	*now = now.Add(20 * time.Second)
	fails(t, dir, sensor.RateLimit, *now)
	if _, err := f.keyring.Tick(context.Background()); err != nil || endpoint.calls() != 2 {
		t.Errorf("20 s later: %d reads, %v", endpoint.calls(), err)
	}
}

func TestAFailureFromBeforeTheFoldersBadgeIsIgnored(t *testing.T) {
	f, endpoint, dir, now := failureRig(t)
	*now = testNow.Add(2 * time.Minute)
	fails(t, dir, sensor.AccountOnHold, testNow.Add(-time.Second))
	result, err := f.keyring.Tick(context.Background())
	if err != nil || len(result.Failures) != 0 || endpoint.calls() != 1 {
		t.Errorf("failures %+v, %d reads, %v", result.Failures, endpoint.calls(), err)
	}
}

func TestAnOldFailureIsIgnored(t *testing.T) {
	f, _, dir, now := failureRig(t)
	fails(t, dir, sensor.RateLimit, testNow.Add(time.Second))
	*now = testNow.Add(failureKeeps + time.Minute)
	if result, err := f.keyring.Tick(context.Background()); err != nil || len(result.Failures) != 0 {
		t.Errorf("failures %+v, %v", result.Failures, err)
	}
}

func TestAFailureDoesNotCutA429Short(t *testing.T) {
	f, endpoint, dir, now := failureRig(t)
	if err := f.keyring.QuotaStore.Update(context.Background(), func(c *quota.Cache) error {
		c.Record(1, quota.Reading{}, &quota.StatusError{Status: 429}, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	*now = testNow.Add(2 * time.Minute)
	fails(t, dir, sensor.RateLimit, *now)
	if _, err := f.keyring.Tick(context.Background()); err != nil || endpoint.calls() != 1 {
		t.Errorf("%d reads, %v: a failure cut the wait short", endpoint.calls(), err)
	}
}

package coordinator

// A pass over many folders leaves a folder whose locks stay held to the next
// pass, and reaches the ones after it without the nine seconds a command that
// names the folder would wait.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// promptly is well under one ordinary lock wait, and over two brief ones on a
// loaded machine.
const promptly = 6 * time.Second

// occupy holds dir's own lock until the returned func lets it go.
func occupy(t *testing.T, dir string) func() {
	t.Helper()
	lock := dir + ".lock"
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	ahead := time.Now().Add(time.Hour)
	if err := os.Chtimes(lock, ahead, ahead); err != nil {
		t.Fatal(err)
	}

	return func() { _ = os.Remove(lock) }
}

func deliveredFolders(t *testing.T, f *fixture, names ...string) []string {
	t.Helper()
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		dir := filepath.Join(f.root, name, "claude")
		if _, err := f.keyring.Deliver(context.Background(), "1", dir); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}

	return dirs
}

func TestRedeliverReachesTheFoldersAfterABusyOne(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	dirs := deliveredFolders(t, f, "a-busy", "b-free", "c-free")
	release := occupy(t, dirs[0])
	old := badgeTokens(t, dirs[0]).AccessToken
	// A renewal somewhere else: every folder now holds a revoked token.
	if _, err := f.keyring.Renewal.EnsureFresh(context.Background(), "1", beyondAnyToken); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	written, err := f.keyring.Redeliver(context.Background())
	if took := time.Since(start); took > promptly {
		t.Errorf("the pass took %s", took)
	}
	if written != 2 || !errors.Is(err, platform.ErrLockTimeout) {
		t.Fatalf("rewrote %d (%v), want the two free folders and the busy one reported", written, err)
	}
	for _, dir := range dirs[1:] {
		if badgeTokens(t, dir).AccessToken == old {
			t.Errorf("%s still holds the revoked token", dir)
		}
	}

	release()
	if written, err := f.keyring.Redeliver(context.Background()); written != 1 || err != nil {
		t.Fatalf("the next pass rewrote %d (%v), want the folder that was busy", written, err)
	}
	if badgeTokens(t, dirs[0]).AccessToken == old {
		t.Error("the folder that was busy was never rewritten")
	}
}

func TestADeliveryIsNotDelayedByTheAccountsBusyFolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	dirs := deliveredFolders(t, f, "a-busy", "b-free")
	defer occupy(t, dirs[0])()
	f.expireAccount(t, 1, 20*time.Minute)

	start := time.Now()
	delivered, err := f.keyring.Deliver(context.Background(), "1", filepath.Join(f.root, "new", "claude"))
	if took := time.Since(start); err != nil || took > promptly {
		t.Fatalf("delivered after %s: %v", took, err)
	}
	if delivered.Redelivered != 1 || !errors.Is(delivered.Siblings, platform.ErrLockTimeout) {
		t.Errorf("redelivered %d (%v), want the free one and the busy one reported", delivered.Redelivered, delivered.Siblings)
	}
}

func TestAutoSwapDecidesABusyFolderAgainOnTheNextRun(t *testing.T) {
	t.Parallel()
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	release := occupy(t, rig.dir)

	start := time.Now()
	results, err := rig.keyring.AutoSwap(context.Background())
	if took := time.Since(start); err != nil || took > promptly {
		t.Fatalf("the run took %s: %v", took, err)
	}
	if len(results) != 1 || results[0].Swapped || results[0].Error == "" {
		t.Fatalf("results = %+v, want a failed swap", results)
	}
	release()
	if results, err = rig.keyring.AutoSwap(context.Background()); err != nil || !results[0].Swapped {
		t.Fatalf("the next run: %+v (%v)", results, err)
	}
}

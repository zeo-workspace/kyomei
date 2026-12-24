package quota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

func TestThePendingResetSurvivesUntilItsOwnRequestIsCleared(t *testing.T) {
	store := &ResetStore{Path: filepath.Join(t.TempDir(), "state", "resets.json")}
	ctx := context.Background()
	if _, ok, err := store.Pending("acct/org"); ok || err != nil {
		t.Fatalf("an absent file: %v, %v", ok, err)
	}
	sent := PendingReset{Account: 2, GrantID: "g-1", RequestID: "r-1", SentAt: resetsNow, Left: 2}
	if err := store.Put(ctx, "acct/org", sent); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(store.Path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v; want 0600", info, err)
	}
	got, ok, err := store.Pending("acct/org")
	if err != nil || !ok || got != sent {
		t.Fatalf("pending = %+v, %v, %v", got, ok, err)
	}
	if _, ok, _ := store.Pending("other/org"); ok {
		t.Error("another account answers with this one's request")
	}

	if err := store.Clear(ctx, "acct/org", "r-other"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Pending("acct/org"); !ok {
		t.Error("clearing another request dropped this one")
	}
	if err := store.Clear(ctx, "acct/org", "r-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Pending("acct/org"); ok {
		t.Error("the request outlived its clear")
	}
}

// A second request must never replace one whose answer is still open.
func TestPutRefusesASecondPendingRequest(t *testing.T) {
	store := &ResetStore{Path: filepath.Join(t.TempDir(), "resets.json")}
	ctx := context.Background()
	if err := store.Put(ctx, "a", PendingReset{GrantID: "g-1", RequestID: "r-1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "a", PendingReset{GrantID: "g-2", RequestID: "r-2"}); err == nil {
		t.Error("a second request replaced the pending one")
	}
	if got, _, _ := store.Pending("a"); got.RequestID != "r-1" {
		t.Errorf("pending = %+v", got)
	}
}

func TestADamagedResetFileIsAnErrorAndStays(t *testing.T) {
	store := &ResetStore{Path: filepath.Join(t.TempDir(), "resets.json")}
	for _, content := range []string{`{"version": 1, "pend`, `{"version": 9}`} {
		if err := os.WriteFile(store.Path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Pending("a"); err == nil {
			t.Errorf("%s reads as no pending request", content)
		}
		if err := store.Put(context.Background(), "a", PendingReset{RequestID: "r"}); err == nil {
			t.Errorf("%s was written over", content)
		}
		if raw, _ := os.ReadFile(store.Path); string(raw) != content {
			t.Errorf("the damaged file became %s", raw)
		}
	}
}

func TestOneRunPerAccountHoldsTheReset(t *testing.T) {
	store := &ResetStore{Path: filepath.Join(t.TempDir(), "resets.json")}
	release, err := store.Hold(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := store.Hold(short, 1); !errors.Is(err, platform.ErrLockTimeout) {
		t.Errorf("a second run on the account: %v, want ErrLockTimeout", err)
	}
	other, err := store.Hold(context.Background(), 2)
	if err != nil {
		t.Fatalf("another account waits for this one: %v", err)
	}
	other()
	release()
	again, err := store.Hold(context.Background(), 1)
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	again()
}

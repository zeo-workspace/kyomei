package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// One folder whose locks stay held does not keep a renewed badge from the
// folders after it, and gets its own once the locks are let go: nothing would
// come back for it before the next renewal, hours later.
func TestTheWatchServesTheOtherFoldersBeforeABusyOne(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	busy, free := filepath.Join(filepath.Dir(r.jail), "a-busy"), filepath.Join(filepath.Dir(r.jail), "b-free")
	for _, dir := range []string{busy, free} {
		if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", dir); code != exitActed {
			t.Fatalf("pull into %s exit %d: %s", dir, code, stderr)
		}
	}
	lock, ahead := busy+".lock", time.Now().Add(time.Hour)
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lock, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	fresh := r.renewOnCoordinator(t, "n")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.cli(ctx, "pull", "--watch") }()
	defer func() { cancel(); <-done }()

	start := time.Now()
	waitFor(t, "the free folder's badge", func() bool { return holds(free, fresh) })
	if took := time.Since(start); took > 6*time.Second {
		t.Errorf("the free folder waited %s for the busy one", took)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the busy folder's badge", func() bool { return holds(busy, fresh) })
}

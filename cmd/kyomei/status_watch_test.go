package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// markWatchPass writes the mark a `pull --watch` pass leaves, dated at.
func markWatchPass(t *testing.T, at time.Time) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := platform.DefaultPaths(os.Getenv, home)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(paths.QuotaFile), "pull-watch.alive")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// C7: on 2026-12-16 the member's watch was not running and a badge had expired
// three hours before, and `status` exited 0. Each now exits 1 and names the fix.
func TestStatusExitsOneWhenNothingKeepsTheFoldersCurrent(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)

	// No watch has ever run.
	code, stdout, stderr := r.cli(context.Background(), "status")
	if code != exitError || !strings.Contains(stdout, "NOT running") || !strings.Contains(stderr, "systemctl --user enable --now kyomei-pull") {
		t.Errorf("no watch: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	// A watch ran, but long ago.
	markWatchPass(t, time.Now().Add(-time.Hour))
	if code, _, _ := r.cli(context.Background(), "status"); code != exitError {
		t.Errorf("a watch last seen an hour ago: exit %d, want 1", code)
	}

	// A watch is running and the badge is good: nothing to say.
	markWatchPass(t, time.Now())
	code, stdout, stderr = r.cli(context.Background(), "status", "--json")
	var view statusView
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("status --json = %s (%v)", stdout, err)
	}
	if code != exitActed || !view.Watch.Running || len(view.Problems) != 0 {
		t.Errorf("a running watch: exit %d, %+v, stderr %q", code, view, stderr)
	}

	// An expired badge needs the member even with a watch running.
	expired, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": cliToken("sk-ant-oat01-", "a"), "expiresAt": time.Now().Add(-3 * time.Hour).UnixMilli(),
	}})
	if err := os.WriteFile(filepath.Join(r.jail, ".credentials.json"), expired, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = r.cli(context.Background(), "status", "--json")
	view = statusView{}
	_ = json.Unmarshal([]byte(stdout), &view)
	if code != exitError || len(view.Problems) != 1 || !strings.Contains(view.Problems[0], "kyomei pull --config-dir "+r.jail) {
		t.Errorf("an expired badge: exit %d, problems %q", code, view.Problems)
	}
}

// The watch leaves its mark on a pass, which is what `status` reads.
func TestAWatchPassLeavesTheMarkStatusReads(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.cli(ctx, "pull", "--watch")
	}()
	defer func() { cancel(); <-done }()
	waitFor(t, "status to see the watch running", func() bool {
		code, _, _ := r.cli(context.Background(), "status")

		return code == exitActed
	})
}

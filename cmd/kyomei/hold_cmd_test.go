package main

// `kyomei hold` (ROADMAP 2.10): a folder stays on its account until a time,
// whatever its policy or the active account do, and catches up afterwards.

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// runAt is the CLI with its clock moved.
func runAt(now time.Time, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), args, &stdout, &stderr, deps{now: func() time.Time { return now }})

	return code, stdout.String(), stderr.String()
}

func TestAFolderOnHoldIsNotSwappedAndIsReleasedByTime(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	held, free := h.jail(t, "long-task"), h.jail(t, "other")
	for _, dir := range []string{held, free} {
		mustRun(t, "deliver", "1", "--config-dir", dir)
		mustRun(t, "policy", "--config-dir", dir, "--weekly", "90")
	}
	mustRun(t, "hold", "--config-dir", held, "--for", "3m")
	writeQuotaCache(t, map[int]float64{1: 95, 2: 10})
	a, b := cliToken("sk-ant-oat01-", "a"), cliToken("sk-ant-oat01-", "b")

	if code, _, stderr := runCLIWith(context.Background(), "tick"); code != exitActed {
		t.Fatalf("tick exit %d: %s", code, stderr)
	}
	if !holds(held, a) || !holds(free, b) {
		t.Fatal("the folder on hold moved, or the other one did not")
	}
	if _, stdout, _ := runCLIWith(context.Background(), "policy", "--list"); !strings.Contains(stdout, "on hold until") {
		t.Errorf("policy --list does not say the folder is on hold:\n%s", stdout)
	}
	if _, stdout, _ := runCLIWith(context.Background(), "hold", "--list"); !strings.Contains(stdout, held) || strings.Contains(stdout, free) {
		t.Errorf("hold --list = %q", stdout)
	}

	if code, _, stderr := runAt(time.Now().Add(4*time.Minute), "tick"); code != exitActed {
		t.Fatalf("tick after the hold exit %d: %s", code, stderr)
	}
	if !holds(held, b) {
		t.Error("the folder was not swapped once the hold ended")
	}
}

func TestAFollowerOnHoldCatchesUpWithTheActiveAccount(t *testing.T) {
	a, b := cliToken("sk-ant-oat01-", "a"), cliToken("sk-ant-oat01-", "b")
	for name, end := range map[string]func(t *testing.T, dir string){
		"by time": func(t *testing.T, _ string) {
			t.Helper()
			if code, _, stderr := runAt(time.Now().Add(2*time.Hour), "tick"); code != exitActed && code != exitNothing {
				t.Fatalf("tick exit %d: %s", code, stderr)
			}
		},
		"by hand": func(t *testing.T, dir string) {
			t.Helper()
			mustRun(t, "hold", "--config-dir", dir, "--off")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCLIHost(t, false)
			h.seedTwo(t)
			h.writeHost(t, cliBadge(a), cliIdentity("acct-a", "a@example.invalid"))
			runCLIWith(context.Background(), "switch", "1")
			dir := h.jail(t, "web")
			mustRun(t, "deliver", "--config-dir", dir)
			mustRun(t, "hold", "--config-dir", dir, "--for", "1h")

			if stderr := mustRun(t, "switch", "2"); !strings.Contains(stderr, "on hold until") {
				t.Errorf("switch does not say the follower stays:\n%s", stderr)
			}
			if !holds(dir, a) {
				t.Fatal("the follower on hold moved with the active account")
			}
			writeQuotaCache(t, map[int]float64{1: 10, 2: 10})
			end(t, dir)
			if !holds(dir, b) {
				t.Error("the follower did not catch up when its hold ended")
			}
			if code, _, _ := runCLIWith(context.Background(), "hold", "--config-dir", dir, "--off"); code != exitNothing {
				t.Errorf("the entry is still there: --off exit %d, want 2", code)
			}
		})
	}
}

func TestANamedAccountMovesAFolderOnHold(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "hold", "--config-dir", dir, "--for", "1h")
	mustRun(t, "deliver", "2", "--config-dir", dir)
	if !holds(dir, cliToken("sk-ant-oat01-", "b")) {
		t.Error("a deliver that names the account did not move the folder")
	}
}

func TestHoldRefusesWhatItCannotMean(t *testing.T) {
	h := newCLIHost(t, false)
	dir := h.jail(t, "web")
	for _, args := range [][]string{
		{"hold"},
		{"hold", "--config-dir", dir},
		{"hold", "--config-dir", dir, "--for", "-1h"},
		{"hold", "--config-dir", dir, "--for", "1h", "--off"},
		{"hold", "--for", "1h"},
		{"hold", "--list", "--off"},
	} {
		if code, _, _ := runCLIWith(context.Background(), args...); code != exitError {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
}

func TestMoveDirTakesTheHoldAlong(t *testing.T) {
	s := newMoveDirSandbox(t)
	mustRun(t, "hold", "--config-dir", s.old, "--for", "1h")
	mustRun(t, "move-dir", s.old, s.new, "--apply")
	if _, stdout, _ := runCLIWith(context.Background(), "hold", "--list"); !strings.Contains(stdout, s.new) || strings.Contains(stdout, s.old) {
		t.Errorf("hold --list after the move = %q", stdout)
	}
}

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A member's folders stay current only while a `pull --watch` runs. On
// 2026-12-16 the first member's kyomei-pull.service was disabled, one folder
// had been expired for three hours, and `status` still exited 0
// (docs/ACTIVE-AUTO-SWAP-PROPOSAL.md C7). The watch now leaves a mark on every
// pass, and `status` reads it.

// watchStale is how old the mark may be. A pass runs at least every 90 s (one
// /v1/wait) and a failing watch retries within a minute, so ten minutes
// without one means no watch is running.
const watchStale = 10 * time.Minute

// watchFix is the command a member runs when no watch is running.
const watchFix = "systemctl --user enable --now kyomei-pull"

type watchStatus struct {
	Running    bool       `json:"running"`
	LastPassAt *time.Time `json:"lastPassAt,omitempty"`
}

// line is the watch's row in `status`.
func (w watchStatus) line(now time.Time) string {
	switch {
	case w.Running:
		return "running (last pass " + now.Sub(*w.LastPassAt).Round(time.Second).String() + " ago)"
	case w.LastPassAt != nil:
		return "NOT running: last pass " + now.Sub(*w.LastPassAt).Round(time.Minute).String() + " ago (" + watchFix + ")"
	default:
		return "NOT running: no pass recorded (" + watchFix + ")"
	}
}

// watchAlivePath is the mark's file, beside the usage cache: state, not
// configuration, and private to this machine.
func (a *app) watchAlivePath() string {
	return filepath.Join(filepath.Dir(a.paths.QuotaFile), "pull-watch.alive")
}

// markWatchAlive records one watch pass. A failure only makes `status` report
// the watch as not running, so it is not worth stopping the watch for.
func (a *app) markWatchAlive() {
	path := a.watchAlivePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(a.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// watchStatus reads the mark's age.
func (a *app) watchStatus() watchStatus {
	info, err := os.Stat(a.watchAlivePath())
	if err != nil {
		return watchStatus{}
	}
	last := info.ModTime().UTC()

	return watchStatus{Running: a.now().Sub(last) < watchStale, LastPassAt: &last}
}

// statusProblems lists what needs the member: an expired badge, and folders
// that no watch keeps current.
func statusProblems(view statusView) []string {
	problems := []string{}
	for _, f := range view.Folders {
		if f.State == "expired" {
			problems = append(problems, "the badge in "+f.ConfigDir+" has expired: run `kyomei pull --config-dir "+f.ConfigDir+"` now, and keep a watch running ("+watchFix+")")
		}
	}
	if len(view.Folders) > 0 && !view.Watch.Running {
		problems = append(problems, "no `kyomei pull --watch` is running, so no badge is renewed or swapped: "+watchFix)
	}

	return problems
}

// problemsError makes `status` exit 1 when something needs the member.
func problemsError(problems []string) error {
	if len(problems) == 0 {
		return nil
	}

	return errors.New("needs attention:\n  " + strings.Join(problems, "\n  "))
}

// Command kyomei-hook is the tiny executable the Claude Code hooks invoke. It
// is a separate binary rather than a subcommand of kyomei because SessionEnd
// allows 1.5 s shared across every hook on the machine: startup cost is the
// whole reason it stands apart, so it must not grow a shared import that drags
// the CLI's initialization in with it.
//
// `kyomei-hook stop-failure` is Claude Code's StopFailure hook
// (`kyomei claude-settings --report-failures=on` installs it). Anything else
// reports the version it was built with.
package main

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/sensor"
)

// version is injected at build time with -ldflags "-X main.version=...".
// The "dev" default marks a binary built without that injection.
var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "stop-failure" {
		home, _ := os.UserHomeDir()
		if err := stopFailure(os.Stdin, os.Getenv, home, time.Now()); err != nil {
			// Claude Code ignores the exit code and shows this in its debug log.
			fmt.Fprintln(os.Stderr, "kyomei-hook:", err)
			os.Exit(1)
		}

		return
	}
	fmt.Println(version)
}

// stopFailure records a turn that ended because of its account.
func stopFailure(input io.Reader, getenv func(string) string, home string, now time.Time) error {
	target, err := platform.ResolveTarget("", getenv, home)
	if err != nil {
		return err
	}

	return sensor.RecordStopFailure(input, target.ConfigDir, now)
}

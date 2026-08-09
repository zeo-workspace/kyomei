// Command kyomei-hook is the tiny executable the Claude Code hooks invoke. It
// is a separate binary rather than a subcommand of kyomei because SessionEnd
// allows 1.5 s shared across every hook on the machine: startup cost is the
// whole reason it stands apart, so it must not grow a shared import that drags
// the CLI's initialization in with it.
//
// At this stage it does one thing: report the version it was built with.
package main

import "fmt"

// version is injected at build time with -ldflags "-X main.version=...".
// The "dev" default marks a binary built without that injection.
var version = "dev"

func main() {
	fmt.Println(version)
}

// Command kyomei is the main CLI. It is the reference surface: every other
// surface (TUI, web, MCP, GUI) consumes the same contract this one exposes, so
// anything that exists only elsewhere is in the wrong place.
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

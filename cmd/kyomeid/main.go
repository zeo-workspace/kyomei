// Command kyomeid is the daemon: coordinator plus local server. It is a
// separate binary because its lifetime differs from the CLI's: it outlives
// every individual command.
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

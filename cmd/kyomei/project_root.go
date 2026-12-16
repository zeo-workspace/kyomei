package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// refuseZeoProjectRoot refuses a Zeo project's directory given where its
// Claude Code folder was meant. Zeo points each project's Claude Code at
// `<data>/zeo/projects/<name>-<hash>/claude` (claude_home, patches
// 0237-0240), so a badge written one level up is read by nobody. On
// 2026-12-16 two folders were registered that way and stayed on an
// unrenewed account (docs/ACTIVE-AUTO-SWAP-PROPOSAL.md C8). The answer names
// the folder that was meant.
func refuseZeoProjectRoot(dir string) error {
	if dir == "" {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}
	abs = filepath.Clean(abs)
	projects := filepath.Dir(abs)
	if filepath.Base(projects) != "projects" || filepath.Base(filepath.Dir(projects)) != "zeo" {
		return nil
	}
	child := filepath.Join(abs, "claude")
	if info, err := os.Stat(child); err != nil || !info.IsDir() {
		return nil
	}

	return fmt.Errorf("%s is a Zeo project's directory, not its Claude Code folder; Zeo's agent reads %s -- pass that", abs, child)
}

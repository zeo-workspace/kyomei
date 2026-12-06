package main

// A relative CLAUDE_CONFIG_DIR names the same host as its absolute form
// (story 003 audit, 2026-12-06): Claude Code resolves it against its working
// directory, so `deliver --config-dir $PWD/<it>` reaches the host's own login
// and must be refused like ~/.claude is.

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRefuseHostConfigWhenClaudeConfigDirIsRelative(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(h *cliHost) []string
	}{
		{"deliver into its absolute form", func(h *cliHost) []string { return []string{"deliver", "1", "--config-dir", h.configDir} }},
		{"import from its absolute form", func(h *cliHost) []string { return []string{"import", "--config-dir", h.configDir} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCLIHost(t, true)
			t.Chdir(filepath.Dir(h.configDir))
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Base(h.configDir))
			h.seedTwo(t)
			h.writeHost(t, cliOAuth("x"), cliIdentity("acct-x", "x@example.invalid"))
			snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

			code, _, stderr := runCLIWith(context.Background(), tc.args(h)...)
			if code != exitError {
				t.Fatalf("exit %d, want %d: the host named by a relative CLAUDE_CONFIG_DIR was not refused; stderr: %s", code, exitError, stderr)
			}
			cliRequireUnchanged(t, "the host named by a relative CLAUDE_CONFIG_DIR", snap)
		})
	}
}

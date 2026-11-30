package main

// Story 003, task 4.3 -- `deliver` and `import` refuse the host and name
// `kyomei switch` (R5.6). The host is resolved like the switch resolves it, so
// a CLAUDE_CONFIG_DIR host is refused too.
//
// Hostile halves: the host written differently must still be refused (no
// split), and a sibling that only LOOKS like it must still be served (no
// collapse).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefuseHostConfigNamesSwitch(t *testing.T) {
	refused := []struct {
		name        string
		viaVariable bool
		args        func(h *cliHost) []string
	}{
		{
			name:        "deliver into the CLAUDE_CONFIG_DIR host",
			viaVariable: true,
			args:        func(h *cliHost) []string { return []string{"deliver", "1", "--config-dir", h.configDir} },
		},
		{
			name:        "deliver into the CLAUDE_CONFIG_DIR host written with a dot segment",
			viaVariable: true,
			args:        func(h *cliHost) []string { return []string{"deliver", "1", "--config-dir", h.configDir + "/."} },
		},
		{
			name:        "import from the CLAUDE_CONFIG_DIR host",
			viaVariable: true,
			args:        func(h *cliHost) []string { return []string{"import", "--config-dir", h.configDir} },
		},
		{
			name:        "deliver into ~/.claude",
			viaVariable: false,
			args:        func(h *cliHost) []string { return []string{"deliver", "1", "--config-dir", h.configDir} },
		},
		{
			name:        "import from ~/.claude written with a trailing separator",
			viaVariable: false,
			args:        func(h *cliHost) []string { return []string{"import", "--config-dir", h.configDir + "/"} },
		},
	}

	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			h := newCLIHost(t, tc.viaVariable)
			h.seedTwo(t)
			h.writeHost(t, cliOAuth("x"), cliIdentity("acct-x", "x@example.invalid"))
			snap := cliSnapshot(t, h.credsPath(), h.globalConfig)

			code, stdout, stderr := runCLIWith(context.Background(), tc.args(h)...)
			if code != exitError {
				t.Fatalf("exit %d, want %d: the host was not refused", code, exitError)
			}
			if !strings.Contains(stderr, "kyomei switch") {
				t.Errorf("the refusal does not name `kyomei switch`: %q", stderr)
			}
			if stdout != "" {
				t.Errorf("stdout carries %d bytes on a refusal", len(stdout))
			}
			cliRequireUnchanged(t, "the refused host", snap)
			state, err := h.store.Read()
			if err != nil {
				t.Fatal(err)
			}
			if len(state.Accounts) != 2 || len(state.Deliveries) != 0 {
				t.Errorf("the vault changed on a refusal: %d accounts, %d deliveries", len(state.Accounts), len(state.Deliveries))
			}
		})
	}

	t.Run("a prefix sibling of the host is served", func(t *testing.T) {
		h := newCLIHost(t, true)
		h.seedTwo(t)
		sibling := h.configDir + "-work"

		code, _, stderr := runCLIWith(context.Background(), "deliver", "1", "--config-dir", sibling)
		if code != exitActed {
			t.Fatalf("exit %d, want %d: a directory that only resembles the host was refused: %s", code, exitActed, stderr)
		}
		raw, err := os.ReadFile(filepath.Join(sibling, ".credentials.json"))
		if err != nil || !strings.Contains(string(raw), cliToken("sk-ant-oat01-", "a")) {
			t.Errorf("the sibling did not receive account 1's badge (%v)", err)
		}
	})
}

package main

// `kyomei switch` exits 3 -- blocked until someone acts -- when adopting the
// host's login would share its refresh token with a running Claude Code.

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/platform"
)

func TestSwitchCommandIsBlockedWhileASessionHoldsTheHostLogin(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	h.writeHost(t, cliOAuth("x"), cliIdentity("acct-x", "x@example.invalid"))
	snap := cliSnapshot(t, h.credsPath(), h.globalConfig)
	sessions := func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 31337, ConfigDir: h.configDir}}
	}

	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), []string{"switch", "1", "--json"}, &stdout, &stderr, deps{sessions: sessions})
	if code != exitBlocked {
		t.Fatalf("exit %d, want %d; stderr: %s", code, exitBlocked, stderr.String())
	}
	if !strings.Contains(stderr.String(), "31337") {
		t.Errorf("stderr does not name the holding PID: %s", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout carries %d bytes on a refusal", stdout.Len())
	}
	cliRequireUnchanged(t, "a blocked switch", snap)
}

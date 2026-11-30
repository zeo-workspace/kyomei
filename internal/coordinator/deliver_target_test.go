package coordinator

// Story 003, task 1.2 -- Deliver and Adopt take their paths from the one
// resolver. An explicit directory without .config.json resolves exactly as
// before (R1.5, held by deliver_test.go, unmodified); one WITH .config.json
// uses that legacy file for the identity and its lock (R1.3 wins over R1.5,
// Reviewer L1), because Claude Code does.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

func TestDeliverIntoADirectoryWithALegacyConfigWritesThatFile(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 8*time.Hour), "", false); err != nil {
		t.Fatal(err)
	}

	jail := filepath.Join(f.root, "legacy-jail", "claude")
	if err := os.MkdirAll(jail, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(jail, ".config.json")
	writeJSON(t, legacy, map[string]any{"projects": map[string]any{"/p": map[string]any{}}})

	if _, err := f.keyring.Deliver(context.Background(), "1", jail); err != nil {
		t.Fatal(err)
	}

	settings := readDoc(t, legacy)
	id, err := credential.ReadIdentity(settings[credential.IdentityKey])
	if err != nil || id.EmailAddress != "op@example.invalid" {
		t.Errorf("identity in .config.json = %+v (%v), want op@example.invalid: the legacy global config "+
			"Claude Code reads was not the one written", id, err)
	}
	if _, ok := settings["projects"]; !ok {
		t.Error(".config.json lost its project history (I-8)")
	}
	if _, err := os.Stat(filepath.Join(jail, ".claude.json")); !os.IsNotExist(err) {
		t.Error("a .claude.json was created beside .config.json: Claude Code never reads it there")
	}
	for _, lock := range []string{
		filepath.Join(jail, ".oauth_refresh.lock"),
		jail + ".lock",
		filepath.Join(jail, ".config.json.lock"),
		filepath.Join(jail, ".claude.json.lock"),
	} {
		if _, err := os.Stat(lock); !os.IsNotExist(err) {
			t.Errorf("lock %s left behind", lock)
		}
	}
}

func TestAdoptReadsTheIdentityFromALegacyConfig(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "legacy-login", 8*time.Hour)
	// Move the identity from .claude.json to .config.json: Claude Code reads
	// the legacy file when it exists, so that is where the login's identity is.
	if err := os.Rename(filepath.Join(dir, ".claude.json"), filepath.Join(dir, ".config.json")); err != nil {
		t.Fatal(err)
	}

	stored, _, err := f.keyring.Adopt(context.Background(), dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Email != "op@example.invalid" || stored.AccountUUID != "acct-1" {
		t.Errorf("stored email %q, uuid %q: the identity in .config.json was not read", stored.Email, stored.AccountUUID)
	}
}

package main

// `bind` that could not write the badge used to exit 0 and say so on stderr
// alone, so a frontend showed the new account over the old one's badge.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/vault"
)

func TestBindFailsWhenTheBadgeIsNotWritten(t *testing.T) {
	for name, c := range map[string]struct {
		breakIt func(t *testing.T, h *cliHost, dir string)
		want    int
	}{
		"the folder's locks stay held": {func(t *testing.T, _ *cliHost, dir string) {
			t.Helper()
			lock, ahead := dir+".lock", time.Now().Add(time.Hour)
			if err := os.MkdirAll(lock, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(lock, ahead, ahead); err != nil {
				t.Fatal(err)
			}
		}, exitBlocked},
		"the account needs a login": {func(t *testing.T, h *cliHost, _ string) {
			t.Helper()
			if err := h.store.Update(context.Background(), func(st *vault.State) error {
				st.Accounts[1].Quarantined = true

				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}, exitBlocked},
		"the folder cannot be written": {func(t *testing.T, _ *cliHost, dir string) {
			t.Helper()
			path := filepath.Join(dir, ".credentials.json")
			if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, exitError},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCLIHost(t, false)
			h.seedTwo(t)
			dir := h.jail(t, "web")
			mustRun(t, "deliver", "1", "--config-dir", dir)
			c.breakIt(t, h, dir)

			code, stdout, stderr := runCLIWith(context.Background(), "bind", "2", "--config-dir", dir, "--json")
			if code != c.want {
				t.Errorf("exit %d, want %d: %s", code, c.want, stderr)
			}
			if stdout != "" {
				t.Errorf("a failed bind answered on stdout: %s", stdout)
			}
			if !strings.Contains(stderr, "the binding is recorded") {
				t.Errorf("stderr does not say the choice was kept: %s", stderr)
			}
			if f := listSync(t).Folders; len(f) != 1 || f[0].Binding != "2" {
				t.Errorf("folders = %+v, want the binding recorded", f)
			}
		})
	}
}

func TestDeliverSaysWhereTheFoldersOwnLoginWent(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.project(t, "web", cliOAuth("own"))
	stderr := mustRun(t, "deliver", "1", "--config-dir", dir)
	if !strings.Contains(stderr, "account 3 in the vault") {
		t.Errorf("stderr = %s", stderr)
	}
	state, err := h.store.Read()
	if err != nil || len(state.Accounts) != 3 {
		t.Fatalf("accounts = %d (%v), want the login added", len(state.Accounts), err)
	}
	if tokens, err := credential.ReadTokens(state.Accounts[2].OAuth); err != nil || tokens.RefreshToken != cliToken("sk-ant-ort01-", "own") {
		t.Errorf("the stored login is not the folder's (%v)", err)
	}
}

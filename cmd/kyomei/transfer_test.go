package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// useVault points the CLI at the vault under root, sandboxing every variable
// that would otherwise reach the operator's own Claude Code.
func useVault(t *testing.T, root string) *vault.Store {
	t.Helper()
	paths := platform.Paths{VaultFile: filepath.Join(root, "data", "v.json"), KeyFile: filepath.Join(root, "cfg", "k")}
	t.Setenv("KYOMEI_VAULT", paths.VaultFile)
	t.Setenv("KYOMEI_KEY", paths.KeyFile)
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg-data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	return vault.New(paths)
}

func passphraseFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(path, []byte("correct horse battery staple\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func listAccounts(t *testing.T) []map[string]any {
	t.Helper()
	code, stdout, stderr := runCLI("list", "--json")
	if code != exitActed {
		t.Fatalf("list exit %d: %s", code, stderr)
	}
	var view struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}

	return view.Accounts
}

// A full export moves the account: the source stops renewing and delivering
// it, the file is encrypted, and the destination gets a renewable slot.
func TestAFullExportMovesTheAccount(t *testing.T) {
	source := useVault(t, t.TempDir())
	if err := source.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Alias: "work", Email: "a@example.invalid", OAuth: cliOAuth("a"), Identity: cliIdentity("a", "a@example.invalid")})
		st.RecordDelivery("/jail/claude", 1)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pass := passphraseFile(t)
	out := filepath.Join(t.TempDir(), "accounts.kyomei")

	if code, stdout, stderr := runCLI("export", "work", "--out", out, "--passphrase-file", pass); code != exitActed || stdout != out+"\n" {
		t.Fatalf("export exit %d, stdout %q: %s", code, stdout, stderr)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("sk-ant-")) || bytes.Contains(raw, []byte("example.invalid")) {
		t.Fatal("the export file holds a token or an e-mail in clear (I-9)")
	}
	if info, _ := os.Stat(out); info.Mode().Perm() != 0o600 {
		t.Errorf("export mode %o, want 0600", info.Mode().Perm())
	}

	// The source: exported, undelivered, refusing to renew (exit 3).
	accounts := listAccounts(t)
	if accounts[0]["poolStatus"] != "exported" || len(accounts[0]["deliveries"].([]any)) != 0 {
		t.Errorf("source after export: %v", accounts[0])
	}
	if code, _, stderr := runCLI("renew", "1"); code != exitBlocked {
		t.Errorf("renew of an exported account exit %d, want 3: %s", code, stderr)
	}
	if code, _, _ := runCLI("export", "1", "--out", out+".2", "--passphrase-file", pass); code != exitBlocked {
		t.Errorf("a second export of the same account exit %d, want 3", code)
	}
	if _, err := os.Stat(out + ".2"); !os.IsNotExist(err) {
		t.Error("a refused export left a file behind")
	}

	// The destination: a renewable slot, then nothing new on a second restore.
	useVault(t, t.TempDir())
	if code, stdout, stderr := runCLI("restore", out, "--passphrase-file", pass); code != exitActed || stdout != "1\tadded\ta@example.invalid\n" {
		t.Fatalf("restore exit %d, stdout %q: %s", code, stdout, stderr)
	}
	accounts = listAccounts(t)
	if accounts[0]["poolStatus"] != "eligible" || accounts[0]["accessOnly"] != false || accounts[0]["alias"] != "work" {
		t.Errorf("destination after restore: %v", accounts[0])
	}
	if code, _, _ := runCLI("restore", out, "--passphrase-file", pass); code != exitNothing {
		t.Errorf("a second restore exit %d, want 2", code)
	}
}

// An access-only export copies badges: the source is untouched, and the
// destination holds an account that cannot renew.
func TestAnAccessOnlyExportLeavesTheSourceAlone(t *testing.T) {
	source := useVault(t, t.TempDir())
	_ = source.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: cliOAuth("a")})
		st.RecordDelivery("/jail/claude", 1)

		return nil
	})
	before, _ := os.ReadFile(os.Getenv("KYOMEI_VAULT"))
	pass := passphraseFile(t)
	out := filepath.Join(t.TempDir(), "badges.kyomei")

	if code, _, stderr := runCLI("export", "--access-only", "--out", out, "--passphrase-file", pass); code != exitActed {
		t.Fatalf("export exit %d: %s", code, stderr)
	}
	after, _ := os.ReadFile(os.Getenv("KYOMEI_VAULT"))
	if !bytes.Equal(before, after) {
		t.Error("an access-only export rewrote the source vault")
	}

	useVault(t, t.TempDir())
	if code, _, stderr := runCLI("restore", out, "--passphrase-file", pass); code != exitActed {
		t.Fatalf("restore exit %d: %s", code, stderr)
	}
	if accounts := listAccounts(t); accounts[0]["accessOnly"] != true {
		t.Errorf("destination after an access-only restore: %v", accounts[0])
	}
}

func TestExportRefusesToOverwrite(t *testing.T) {
	seededVault(t)
	out := filepath.Join(t.TempDir(), "taken")
	if err := os.WriteFile(out, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI("export", "--out", out, "--passphrase-file", passphraseFile(t)); code != exitError {
		t.Errorf("export over an existing file exit %d, want 1", code)
	}
	if raw, _ := os.ReadFile(out); string(raw) != "keep me" {
		t.Error("export overwrote an existing file")
	}
}

func TestRestoreWithAWrongPassphraseChangesNothing(t *testing.T) {
	useVault(t, t.TempDir())
	_ = vault.New(platform.Paths{VaultFile: os.Getenv("KYOMEI_VAULT"), KeyFile: os.Getenv("KYOMEI_KEY")}).
		Update(context.Background(), func(st *vault.State) error {
			st.Upsert(vault.Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: cliOAuth("a")})

			return nil
		})
	out := filepath.Join(t.TempDir(), "f")
	if code, _, stderr := runCLI("export", "--access-only", "--out", out, "--passphrase-file", passphraseFile(t)); code != exitActed {
		t.Fatalf("export exit %d: %s", code, stderr)
	}

	useVault(t, t.TempDir())
	wrong := filepath.Join(t.TempDir(), "wrong")
	_ = os.WriteFile(wrong, []byte("not the right passphrase"), 0o600)
	if code, _, _ := runCLI("restore", out, "--passphrase-file", wrong); code != exitError {
		t.Errorf("restore with a wrong passphrase exit %d, want 1", code)
	}
	if _, err := os.Stat(os.Getenv("KYOMEI_VAULT")); !os.IsNotExist(err) {
		t.Error("a failed restore created the vault")
	}
}

func TestReactivateLetsAnExportedAccountRenewAgain(t *testing.T) {
	store := seededVault(t)
	_ = store.Update(context.Background(), func(st *vault.State) error {
		st.MarkExported(1, time.Now())

		return nil
	})
	if code, _, stderr := runCLI("reactivate", "1"); code != exitActed {
		t.Fatalf("reactivate exit %d: %s", code, stderr)
	}
	if code, _, _ := runCLI("reactivate", "1"); code != exitNothing {
		t.Errorf("reactivating an account not exported exit %d, want 2", code)
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// seededVault points the CLI at a temporary vault holding two accounts.
func seededVault(t *testing.T) *vault.Store {
	t.Helper()
	root := t.TempDir()
	paths := platform.Paths{VaultFile: filepath.Join(root, "data", "v.json"), KeyFile: filepath.Join(root, "cfg", "k")}
	t.Setenv("KYOMEI_VAULT", paths.VaultFile)
	t.Setenv("KYOMEI_KEY", paths.KeyFile)
	// list reads the host's Claude Code to derive the active account: every
	// variable that locates it points into the sandbox, never the operator's
	// own ~/.claude (story 003, task 4.2).
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg-data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	store := vault.New(paths)
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: json.RawMessage(`{"accessToken":"x","expiresAt":1}`)})
		st.Upsert(vault.Account{AccountUUID: "b", Alias: "home", Email: "b@example.invalid", OAuth: json.RawMessage(`{"accessToken":"y","expiresAt":1}`)})
		st.RecordDelivery("/jail/claude", 1)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return store
}

func runCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), args, &stdout, &stderr, deps{secrets: testSecrets})

	return code, stdout.String(), stderr.String()
}

func TestAliasNamesASlotAndKeepsItsDeliveries(t *testing.T) {
	store := seededVault(t)
	if code, _, stderr := runCLI("alias", "a@example.invalid", "work"); code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	got, err := state.Resolve("work")
	if err != nil || got.Number != 1 {
		t.Fatalf("Resolve(work) = %v, %v", got, err)
	}
	if len(state.Deliveries) != 1 || state.Deliveries[0].Account != 1 {
		t.Errorf("deliveries changed: %+v", state.Deliveries)
	}
}

func TestAliasRefusesANameAnotherSlotAnswersTo(t *testing.T) {
	seededVault(t)
	for _, name := range []string{"home", "b@example.invalid", "2"} {
		if code, _, _ := runCLI("alias", "1", name); code != exitError {
			t.Errorf("alias 1 %q: exit %d, want %d", name, code, exitError)
		}
	}
	if code, _, stderr := runCLI("alias", "9", "x"); code != exitError || !strings.Contains(stderr, "no account") {
		t.Errorf("unknown slot: exit %d, %q", code, stderr)
	}
}

func TestAnEmptyAliasClearsIt(t *testing.T) {
	store := seededVault(t)
	if code, _, stderr := runCLI("alias", "home", ""); code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	state, _ := store.Read()
	if state.Accounts[1].Alias != "" {
		t.Errorf("alias = %q, want cleared", state.Accounts[1].Alias)
	}
}

func TestListJSONIsTheVersionedContract(t *testing.T) {
	seededVault(t)
	code, stdout, _ := runCLI("list", "--json")
	if code != exitActed {
		t.Fatalf("exit %d", code)
	}
	var view struct {
		SchemaVersion int `json:"schemaVersion"`
		Accounts      []struct {
			Number     int      `json:"number"`
			AuthStatus string   `json:"authStatus"`
			Deliveries []string `json:"deliveries"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	if view.SchemaVersion != 1 || len(view.Accounts) != 2 || view.Accounts[0].AuthStatus != "expired" || len(view.Accounts[0].Deliveries) != 1 {
		t.Errorf("view = %+v", view)
	}
	if strings.Contains(stdout, `"x"`) {
		t.Error("list --json printed a token")
	}
}

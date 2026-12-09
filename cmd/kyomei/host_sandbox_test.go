package main

// Shared fixtures for story 003's CLI tests (switch, list's active account,
// host refusals).
//
// The CLI builds its host target from the process environment, so these tests
// point EVERY variable it reads at a temporary directory -- HOME, XDG_*,
// CLAUDE_CONFIG_DIR, KYOMEI_VAULT, KYOMEI_KEY -- before running a command
// (design.md, Testing Strategy: "a sandbox home"). t.Setenv makes each test
// sequential, so no parallel test can observe the change; and nothing here
// can reach the operator's own ~/.claude or ~/.claude.json, even when the code
// under test resolves the host wrongly.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

type cliHost struct {
	root  string
	home  string
	store *vault.Store
	// configDir and globalConfig are the host's two locations, written out
	// literally for the layout the test chose.
	configDir    string
	globalConfig string
}

func (h *cliHost) credsPath() string { return filepath.Join(h.configDir, ".credentials.json") }

// newCLIHost sandboxes the whole environment. With viaVariable false the host
// is <home>/.claude and its global config <home>/.claude.json; with it true,
// CLAUDE_CONFIG_DIR names <root>/cfg and both files live inside it.
func newCLIHost(t *testing.T, viaVariable bool) *cliHost {
	t.Helper()
	root := t.TempDir()
	h := &cliHost{root: root, home: filepath.Join(root, "home")}
	t.Setenv("HOME", h.home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg-data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	if viaVariable {
		h.configDir = filepath.Join(root, "cfg")
		h.globalConfig = filepath.Join(h.configDir, ".claude.json")
		t.Setenv("CLAUDE_CONFIG_DIR", h.configDir)
	} else {
		h.configDir = filepath.Join(h.home, ".claude")
		h.globalConfig = filepath.Join(h.home, ".claude.json")
		t.Setenv("CLAUDE_CONFIG_DIR", "")
	}
	if err := os.MkdirAll(h.configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if home, err := os.UserHomeDir(); err != nil || home != h.home {
		t.Fatalf("the sandbox HOME did not take (%q, %v); refusing to run a command that could reach the real one", home, err)
	}

	paths := platform.Paths{VaultFile: filepath.Join(root, "data", "v.json"), KeyFile: filepath.Join(root, "key", "k")}
	t.Setenv("KYOMEI_VAULT", paths.VaultFile)
	t.Setenv("KYOMEI_KEY", paths.KeyFile)
	h.store = vault.New(paths)

	return h
}

func cliToken(prefix, fill string) string { return prefix + strings.Repeat(fill, 95) }

// cliOAuth is a full claudeAiOauth block that will not need renewing against
// the real clock: the CLI's renewer is the real HTTP one, and a fresh token
// keeps every test off the network.
func cliOAuth(fill string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"accessToken":  cliToken("sk-ant-oat01-", fill),
		"refreshToken": cliToken("sk-ant-ort01-", fill),
		"expiresAt":    time.Now().Add(8 * time.Hour).UnixMilli(),
		"scopes":       []string{"user:inference", "user:profile"},
	})

	return raw
}

func cliBadge(accessToken string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"accessToken": accessToken,
		"expiresAt":   time.Now().Add(8 * time.Hour).UnixMilli(),
		"scopes":      []string{"user:inference", "user:profile"},
	})

	return raw
}

func cliIdentity(uuid, email string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"accountUuid": uuid, "emailAddress": email})

	return raw
}

// seedTwo stores account 1 (a@, uuid a) and account 2 (b@, alias home).
func (h *cliHost) seedTwo(t *testing.T) {
	t.Helper()
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-a", Email: "a@example.invalid", OAuth: cliOAuth("a"), Identity: cliIdentity("acct-a", "a@example.invalid")})
		st.Upsert(vault.Account{AccountUUID: "acct-b", Alias: "home", Email: "b@example.invalid", OAuth: cliOAuth("b"), Identity: cliIdentity("acct-b", "b@example.invalid")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (h *cliHost) writeHost(t *testing.T, block, identity json.RawMessage) {
	t.Helper()
	creds := map[string]any{"mcpOAuth": map[string]any{"figma|abc": map[string]any{"clientId": "registered-only"}}}
	if block != nil {
		creds["claudeAiOauth"] = block
	}
	global := map[string]any{"projects": map[string]any{"/p": map[string]any{}}, "userID": "machine-synthetic-1"}
	if identity != nil {
		global["oauthAccount"] = identity
	}
	writeCLIFile(t, h.credsPath(), creds)
	writeCLIFile(t, h.globalConfig, global)
}

func writeCLIFile(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func cliSnapshot(t *testing.T, paths ...string) map[string][]byte {
	t.Helper()
	snap := map[string][]byte{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			snap[p] = nil

			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		snap[p] = raw
	}

	return snap
}

func cliRequireUnchanged(t *testing.T, what string, snap map[string][]byte) {
	t.Helper()
	for p, want := range snap {
		got, err := os.ReadFile(p)
		if want == nil {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: %s was created", what, p)
			}

			continue
		}
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %s changed", what, p)
		}
	}
}

// hostAccessToken reads the access token the host's Claude Code would use.
func (h *cliHost) hostAccessToken(t *testing.T) (access string, hasRefresh bool) {
	t.Helper()
	raw, err := os.ReadFile(h.credsPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OAuth map[string]json.RawMessage `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(doc.OAuth["accessToken"], &access)
	_, hasRefresh = doc.OAuth["refreshToken"]

	return access, hasRefresh
}

func identityEmail(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OAuthAccount struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	return doc.OAuthAccount.EmailAddress
}

func runCLIWith(ctx context.Context, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(ctx, args, &stdout, &stderr, deps{secrets: testSecrets})

	return code, stdout.String(), stderr.String()
}

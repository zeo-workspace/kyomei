package coordinator

// Shared fixtures for story 003's coordinator tests (switch, archive,
// redeliver to the host, active account). They build on deliver_test.go's
// fixture -- same fixed clock, same CountingRenewer -- and add a sandbox home
// whose ~/.claude is the "host". Nothing here reads the real HOME or the real
// environment: Getenv and Home reach the Keyring as values.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// noHostEnv is an environment with nothing set: CLAUDE_CONFIG_DIR is unset, so
// the host is <home>/.claude.
func noHostEnv(string) string { return "" }

type switchFixture struct {
	*fixture
	home   string
	target platform.ClaudeTarget
	events *bytes.Buffer
}

// newSwitchFixture builds a keyring over a sandbox vault and a sandbox home.
// The target is the HOST layout written out literally (design.md, briefing 13
// §5.1): credentials inside ~/.claude, the global config beside it.
func newSwitchFixture(t *testing.T) *switchFixture {
	t.Helper()
	f := newFixture(t)
	home := filepath.Join(f.root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	events := &bytes.Buffer{}
	f.keyring.Events = observability.NewEmitter(events, slog.LevelDebug)
	f.keyring.Getenv = noHostEnv
	f.keyring.Home = home

	return &switchFixture{
		fixture: f,
		home:    home,
		target: platform.ClaudeTarget{
			ConfigDir:    filepath.Join(home, ".claude"),
			GlobalConfig: filepath.Join(home, ".claude.json"),
		},
		events: events,
	}
}

func (sf *switchFixture) credsPath() string {
	return filepath.Join(sf.home, ".claude", ".credentials.json")
}

func (sf *switchFixture) globalPath() string { return filepath.Join(sf.home, ".claude.json") }

// lockPaths are the host's three locks, in Claude Code's order.
func (sf *switchFixture) lockPaths() []string {
	return []string{
		filepath.Join(sf.home, ".claude", ".oauth_refresh.lock"),
		filepath.Join(sf.home, ".claude.lock"),
		filepath.Join(sf.home, ".claude.json.lock"),
	}
}

// fullOAuth is a claudeAiOauth block as `claude auth login` writes it, refresh
// token included. fill picks the token bodies; distinct fills, distinct tokens.
func fullOAuth(fill string, expiresAt time.Time) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"accessToken":      token("sk-ant-oat01-", fill),
		"refreshToken":     token("sk-ant-ort01-", fill),
		"expiresAt":        expiresAt.UnixMilli(),
		"scopes":           []string{"user:inference", "user:profile"},
		"subscriptionType": "max",
	})
	if err != nil {
		panic(err)
	}

	return raw
}

// badgeOAuth is the block a delivery leaves: no refreshToken key at all.
func badgeOAuth(accessToken string, expiresAt time.Time) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"accessToken":      accessToken,
		"expiresAt":        expiresAt.UnixMilli(),
		"scopes":           []string{"user:inference", "user:profile"},
		"subscriptionType": "max",
	})
	if err != nil {
		panic(err)
	}

	return raw
}

func identityOf(uuid, email string) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"accountUuid":      uuid,
		"emailAddress":     email,
		"organizationUuid": "org-" + uuid,
		"displayName":      "Synthetic " + uuid,
	})
	if err != nil {
		panic(err)
	}

	return raw
}

// seed stores one account in the sandbox vault and returns it as stored.
func (sf *switchFixture) seed(t *testing.T, uuid, email, fill string, expiresIn time.Duration) vault.Account {
	t.Helper()
	var stored vault.Account
	if err := sf.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		slot, _ := st.Upsert(vault.Account{
			AccountUUID: uuid,
			Email:       email,
			OAuth:       fullOAuth(fill, testNow.Add(expiresIn)),
			Identity:    identityOf(uuid, email),
		})
		stored = *slot

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return stored
}

func (sf *switchFixture) recordDelivery(t *testing.T, dir string, account int) {
	t.Helper()
	if err := sf.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.RecordDelivery(dir, account)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func badgeOf(t *testing.T, oauth json.RawMessage) json.RawMessage {
	t.Helper()
	badge, err := credential.Badge(oauth)
	if err != nil {
		t.Fatal(err)
	}

	return badge
}

// hostCreds is a host .credentials.json around block: an authorized MCP entry,
// a registered-but-unauthorized one, and a key nobody modelled.
func hostCreds(block json.RawMessage) map[string]any {
	doc := map[string]any{
		"mcpOAuth": map[string]any{
			"figma|abc":  map[string]any{"accessToken": "mcp-access-figma", "refreshToken": "mcp-refresh-figma", "expiresAt": 1},
			"linear|def": map[string]any{"clientId": "registered-only"},
		},
		"pluginSecrets": map[string]any{"synthetic": "kept"},
	}
	if block != nil {
		doc["claudeAiOauth"] = block
	}

	return doc
}

// hostGlobal is a host ~/.claude.json: the identity plus the keys a switch must
// never touch (I-8).
func hostGlobal(identity json.RawMessage) map[string]any {
	doc := map[string]any{
		"projects":               map[string]any{"/p": map[string]any{"allowedTools": []string{}}},
		"userID":                 "machine-synthetic-1",
		"hasCompletedOnboarding": true,
	}
	if identity != nil {
		doc["oauthAccount"] = identity
	}

	return doc
}

func (sf *switchFixture) writeHost(t *testing.T, creds, global map[string]any) {
	t.Helper()
	writeJSON(t, sf.credsPath(), creds)
	writeJSON(t, sf.globalPath(), global)
}

// snapshotFiles records each path's bytes; an absent file records nil.
func snapshotFiles(t *testing.T, paths ...string) map[string][]byte {
	t.Helper()
	snap := make(map[string][]byte, len(paths))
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

func requireUnchanged(t *testing.T, what string, snap map[string][]byte) {
	t.Helper()
	for p, want := range snap {
		got, err := os.ReadFile(p)
		if want == nil {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: %s was created", what, p)
			}

			continue
		}
		if err != nil {
			t.Errorf("%s: %s can no longer be read: %v", what, p, err)

			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: %s changed (%d bytes before, %d after)", what, p, len(want), len(got))
		}
	}
}

// liveBlock is the claudeAiOauth block of the file at path.
func liveBlock(t *testing.T, path string) json.RawMessage {
	t.Helper()
	block, err := credential.Account(readDoc(t, path))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	return block
}

func liveTokens(t *testing.T, path string) credential.Tokens {
	t.Helper()
	tokens, err := credential.ReadTokens(liveBlock(t, path))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	return tokens
}

func hasKey(t *testing.T, block json.RawMessage, key string) bool {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(block, &fields); err != nil {
		t.Fatal(err)
	}
	_, ok := fields[key]

	return ok
}

// sameJSON compares two values as JSON values, not as bytes: a writer may
// re-indent and reorder keys.
func sameJSON(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	decode := func(raw json.RawMessage) any {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("decoding %d bytes: %v", len(raw), err)
		}

		return v
	}

	return reflect.DeepEqual(decode(a), decode(b))
}

func (sf *switchFixture) state(t *testing.T) *vault.State {
	t.Helper()
	st, err := sf.keyring.Store.Read()
	if err != nil {
		t.Fatal(err)
	}

	return st
}

func accountByUUID(st *vault.State, uuid string) *vault.Account {
	for i := range st.Accounts {
		if st.Accounts[i].AccountUUID == uuid {
			return &st.Accounts[i]
		}
	}

	return nil
}

func deliveriesTo(st *vault.State, dir string) []int {
	var accounts []int
	for _, d := range st.Deliveries {
		if d.ConfigDir == dir {
			accounts = append(accounts, d.Account)
		}
	}

	return accounts
}

func vaultTokens(t *testing.T, a *vault.Account) credential.Tokens {
	t.Helper()
	tokens, err := credential.ReadTokens(a.OAuth)
	if err != nil {
		t.Fatal(err)
	}

	return tokens
}

// noTokenIn fails when text carries any token prefix (I-9).
func noTokenIn(t *testing.T, what, text string) {
	t.Helper()
	for _, prefix := range []string{"sk-ant-oat01-", "sk-ant-ort01-", "mcp-access-", "mcp-refresh-"} {
		if strings.Contains(text, prefix) {
			t.Errorf("%s carries a token (prefix %s)", what, prefix)
		}
	}
}

// intOrNil renders an optional account number for a failure message.
func intOrNil(p *int) any {
	if p == nil {
		return nil
	}

	return *p
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// InMemorySecrets stands in for the desktop keyring.
type InMemorySecrets struct {
	mu    sync.Mutex
	items map[string][]byte
	// unavailable answers like a machine with no keyring at all.
	unavailable bool
	// lockedGets is how many more Gets answer "locked" before it opens, like
	// a keyring unlocked a moment after the service started.
	lockedGets int
}

func secretKey(attrs map[string]string) string {
	keys := make([]string, 0, len(attrs))
	for k, v := range attrs {
		keys = append(keys, k+"="+v)
	}
	slices.Sort(keys)

	return strings.Join(keys, " ")
}

func (s *InMemorySecrets) Get(_ context.Context, attrs map[string]string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.unavailable:
		return nil, platform.ErrNoSecretService
	case s.lockedGets > 0:
		s.lockedGets--

		return nil, platform.ErrKeyringLocked
	}
	secret, ok := s.items[secretKey(attrs)]
	if !ok {
		return nil, platform.ErrSecretNotFound
	}

	return secret, nil
}

func (s *InMemorySecrets) Put(_ context.Context, _ string, attrs map[string]string, secret []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unavailable {
		return platform.ErrNoSecretService
	}
	if s.items == nil {
		s.items = map[string][]byte{}
	}
	s.items[secretKey(attrs)] = bytes.Clone(secret)

	return nil
}

func (s *InMemorySecrets) Delete(_ context.Context, attrs map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, secretKey(attrs))

	return nil
}

// testSecrets is the keyring of every test that goes through runCLI: the
// suite must never reach the session bus, and so never a real keyring.
var testSecrets = &InMemorySecrets{}

// memberRig is a coordinator with one account, and a CLI for one member
// machine whose keyring the test controls.
type memberRig struct {
	url        string
	store      *vault.Store
	memberFile string
	jail       string
	secrets    *InMemorySecrets
	// coordinatorQuota is the coordinator's usage cache, apart from the
	// member's own (the rig runs both sides in one environment).
	coordinatorQuota *quota.Store
	// keyring is the coordinator's; its reports file is the one the CLI of
	// this environment reads.
	keyring *coordinator.Keyring
	// sessions are the Claude Code processes of the member's machine: never
	// the ones of the machine the tests run on.
	sessions func() []platform.ClaudeSession
}

func newMemberRig(t *testing.T) *memberRig {
	t.Helper()
	root := t.TempDir()
	store := useVault(t, filepath.Join(root, "coordinator"))
	r := &memberRig{store: store, memberFile: filepath.Join(root, "member", "member.json"), jail: filepath.Join(root, "jail"), secrets: &InMemorySecrets{}}
	t.Setenv("KYOMEI_MEMBER", r.memberFile)
	r.coordinatorQuota = &quota.Store{Path: filepath.Join(root, "coordinator-quota.json")}
	_ = store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: cliOAuth("a")})

		return nil
	})
	paths, err := platform.DefaultPaths(os.Getenv, os.Getenv("HOME"))
	if err != nil {
		t.Fatal(err)
	}
	r.sessions = func() []platform.ClaudeSession { return nil }
	r.keyring = &coordinator.Keyring{
		Store: store, Renewal: &refresh.Renewal{Store: store, Renewer: refuseRenewal{}, Now: time.Now},
		QuotaStore: r.coordinatorQuota, Reports: &coordinator.ReportStore{Path: paths.TeamReportsFile},
	}
	server := &coordinator.Server{
		Keyring: r.keyring,
		Now:     time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		// A watch runs its swap pass each time a wait ends: 200 ms here, not
		// the production 90 s.
		WaitFor: 200 * time.Millisecond,
		// A held /v1/wait notices a renewal within this, so a watch test
		// does not wait the production two seconds.
		WaitPoll: 20 * time.Millisecond,
	}
	_, _ = server.TakeRole(context.Background())
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	r.url = ts.URL

	return r
}

func (r *memberRig) cli(ctx context.Context, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(ctx, args, &stdout, &stderr, deps{secrets: r.secrets, keyringRetry: 20 * time.Millisecond, sessions: r.sessions})

	return code, stdout.String(), stderr.String()
}

// joinApproved joins with extra flags and approves the request.
func (r *memberRig) joinApproved(t *testing.T, extra ...string) {
	t.Helper()
	code, stdout, stderr := r.cli(context.Background(), append([]string{"join", r.url, "--name", "ana", "--access-id", "id.access", "--access-secret-file", r.accessSecretFile(t)}, extra...)...)
	if code != exitActed {
		t.Fatalf("join exit %d: %s", code, stderr)
	}
	if code, _, stderr := r.cli(context.Background(), "team", "approve", strings.TrimSpace(stdout), "--accounts", "1"); code != exitActed {
		t.Fatalf("approve exit %d: %s", code, stderr)
	}
}

const rigAccessSecret = "access-secret-that-must-not-sit-in-a-file"

func (r *memberRig) accessSecretFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "access")
	if err := os.WriteFile(path, []byte(rigAccessSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// secretsInFile reports which of the three secret fields member.json holds.
func (r *memberRig) secretsInFile(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(r.memberFile)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, name := range []string{"signSeed", "encKey", "accessSecret"} {
		if _, ok := fields[name]; ok {
			found = append(found, name)
		}
	}
	if bytes.Contains(raw, []byte(rigAccessSecret)) && !slices.Contains(found, "accessSecret") {
		found = append(found, "accessSecret (by value)")
	}

	return found
}

func TestJoinKeepsTheMembersSecretsInTheKeyring(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	if found := r.secretsInFile(t); len(found) != 0 {
		t.Errorf("member.json holds %v; they belong in the keyring", found)
	}
	var state memberState
	raw, _ := os.ReadFile(r.memberFile)
	_ = json.Unmarshal(raw, &state)
	item, ok := r.secrets.items[secretKey(map[string]string{"service": "kyomei", "kind": "member", "member": state.MemberID})]
	if !ok || !bytes.Contains(item, []byte(rigAccessSecret)) {
		t.Fatalf("the keyring holds %d item(s), none for member %s with its secrets", len(r.secrets.items), state.MemberID)
	}
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Errorf("pull with the keys in the keyring exit %d: %s", code, stderr)
	}
}

// A member.json written by kyomei 0.7.0 holds the three secrets. The first
// run of this kyomei moves them, and the member keeps working throughout.
func TestA070MemberFileIsMovedIntoTheKeyring(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t, "--store-file")
	// 0.7.0 had no "store" field: drop it, leaving the secrets in the file.
	raw, _ := os.ReadFile(r.memberFile)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	delete(fields, "store")
	raw, _ = json.Marshal(fields)
	_ = os.WriteFile(r.memberFile, raw, 0o600)
	if len(r.secretsInFile(t)) != 3 {
		t.Fatalf("the 0.7.0 fixture holds %v, want all three", r.secretsInFile(t))
	}

	code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail)
	if code != exitActed {
		t.Fatalf("pull on a 0.7.0 member file exit %d: %s", code, stderr)
	}
	if found := r.secretsInFile(t); len(found) != 0 {
		t.Errorf("after the migration member.json still holds %v", found)
	}
	if len(r.secrets.items) != 1 {
		t.Errorf("the keyring holds %d item(s) after the migration, want 1", len(r.secrets.items))
	}
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Errorf("pull after the migration exit %d: %s", code, stderr)
	}
}

// With no keyring the file is the only place left, and it must be a choice
// made in the open: asked for by flag, and said on every run.
func TestWithoutAKeyringTheFileIsAnExplicitChoice(t *testing.T) {
	r := newMemberRig(t)
	r.secrets.unavailable = true
	code, _, stderr := r.cli(context.Background(), "join", r.url, "--name", "ana")
	if code != exitError || !strings.Contains(stderr, "--store-file") {
		t.Fatalf("join without a keyring exit %d, want 1 naming --store-file: %s", code, stderr)
	}
	// Refused before the coordinator heard of it: no request left waiting.
	if state, _ := r.store.Read(); len(state.Members) != 0 {
		t.Errorf("a refused join left %d request(s) on the coordinator", len(state.Members))
	}
	if _, err := os.Stat(r.memberFile); err == nil {
		t.Error("a refused join wrote member.json")
	}

	r.joinApproved(t, "--store-file")
	if len(r.secretsInFile(t)) != 3 {
		t.Errorf("--store-file: member.json holds %v, want all three", r.secretsInFile(t))
	}
	code, _, stderr = r.cli(context.Background(), "pull", "--config-dir", r.jail)
	if code != exitActed || !strings.Contains(stderr, "--store-file") {
		t.Errorf("pull under --store-file exit %d, and must say where the keys are: %s", code, stderr)
	}
}

// A 0.7.0 file on a machine with no keyring keeps working, and says why its
// secrets are still there.
func TestA070MemberFileWithoutAKeyringKeepsWorking(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t, "--store-file")
	raw, _ := os.ReadFile(r.memberFile)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	delete(fields, "store")
	raw, _ = json.Marshal(fields)
	_ = os.WriteFile(r.memberFile, raw, 0o600)
	r.secrets.unavailable = true

	code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail)
	if code != exitActed || !strings.Contains(stderr, "no Secret Service") {
		t.Errorf("pull exit %d, want 0 with the reason the keys stayed in the file: %s", code, stderr)
	}
	if len(r.secretsInFile(t)) != 3 {
		t.Error("the secrets left the file with nowhere to go")
	}
}

func TestALockedKeyringBlocksAPullAndAWatchWaitsForIt(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	r.secrets.lockedGets = 1
	code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail)
	if code != exitBlocked || !strings.Contains(stderr, "locked") {
		t.Errorf("pull with a locked keyring exit %d, want 3: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(r.jail, ".credentials.json")); err == nil {
		t.Fatal("a badge was written with the keyring locked")
	}

	// The session unlocks the keyring a moment after the service starts.
	r.secrets.lockedGets = 3
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		code, _, stderr := r.cli(ctx, "pull", "--watch", "--config-dir", r.jail)
		done <- fmt.Sprintf("exit %d: %s", code, stderr)
	}()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(r.jail, ".credentials.json")); err == nil {
			cancel()
			<-done

			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	t.Fatalf("the watch never wrote a badge after the keyring opened; %s", <-done)
}

func writeFile0600(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

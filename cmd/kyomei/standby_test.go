package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// SingleUseUpstream is a token endpoint for both machines: a refresh token
// works once, and a second use is refused the way Anthropic refuses it.
type SingleUseUpstream struct {
	mu     sync.Mutex
	now    func() time.Time
	issued int
	spent  map[string]bool
	reused int
}

func (u *SingleUseUpstream) Renew(_ context.Context, token string) (refresh.Grant, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.spent[token] {
		u.reused++

		return refresh.Grant{}, refresh.ErrInvalidGrant
	}
	u.spent[token] = true
	u.issued++

	return refresh.Grant{
		AccessToken: fmt.Sprintf("sk-ant-oat01-%095d", u.issued), RefreshToken: fmt.Sprintf("sk-ant-ort01-%095d", u.issued),
		ExpiresAt: u.now().Add(8 * time.Hour),
	}, nil
}

func (u *SingleUseUpstream) counts() (issued, reused int) {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.issued, u.reused
}

// twoMachines are the coordinator's and the successor's, behind one arbiter.
// The coordinator's kyomeid is a coordinator.Server in this process.
type twoMachines struct {
	arbiter          string
	leader, member   map[string]string
	upstream         *SingleUseUpstream
	shift            atomic.Int64
	server           *coordinator.Server
	tunnel           *httptest.Server
	up               atomic.Bool
	leaderV, memberV *vault.Store
}

func (m *twoMachines) now() time.Time { return time.Now().Add(time.Duration(m.shift.Load())) }

func machineEnv(root string) map[string]string {
	return map[string]string{
		"HOME": filepath.Join(root, "home"), "XDG_DATA_HOME": filepath.Join(root, "data"), "XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_STATE_HOME": filepath.Join(root, "state"), "CLAUDE_CONFIG_DIR": filepath.Join(root, "claude"),
		"KYOMEI_VAULT": filepath.Join(root, "data", "kyomei", "vault.json"), "KYOMEI_KEY": filepath.Join(root, "config", "kyomei", "vault.key"),
		"KYOMEI_MEMBER": filepath.Join(root, "config", "kyomei", "member.json"),
	}
}

// at runs a command as one of the machines.
func (m *twoMachines) at(t *testing.T, env map[string]string, terminal string, args ...string) (int, string, string) {
	t.Helper()
	for name, value := range env {
		t.Setenv(name, value)
	}
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), args, &stdout, &stderr, m.deps(terminal))

	return code, stdout.String(), stderr.String()
}

func (m *twoMachines) deps(terminal string) deps {
	return deps{
		renewer: m.upstream, now: m.now, secrets: &InMemorySecrets{}, notifier: &FakeNotifier{},
		sessions: func() []platform.ClaudeSession { return nil },
		terminal: func() (io.ReadWriteCloser, error) {
			if terminal == "" {
				return nil, errors.New("no such device")
			}

			return &typedTerminal{Reader: strings.NewReader(terminal)}, nil
		},
	}
}

type typedTerminal struct {
	io.Reader
	shown bytes.Buffer
}

func (t *typedTerminal) Write(p []byte) (int, error) { return t.shown.Write(p) }
func (t *typedTerminal) Close() error                { return nil }

func startDevArbiter(t *testing.T, key ed25519.PublicKey) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("the arbiter runs under node here, which is not on PATH: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, node, filepath.Join("..", "..", "arbiter", "dev.mjs"), "--keys", base64.RawURLEncoding.EncodeToString(key))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait(); cancel() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("the arbiter did not come up: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	return strings.TrimPrefix(strings.TrimSpace(line), "listening ")
}

func newTwoMachines(t *testing.T) *twoMachines {
	t.Helper()
	root := t.TempDir()
	m := &twoMachines{leader: machineEnv(filepath.Join(root, "leader")), member: machineEnv(filepath.Join(root, "member"))}
	m.upstream = &SingleUseUpstream{now: m.now, spent: map[string]bool{}}
	paths, err := platform.DefaultPaths(func(name string) string { return m.leader[name] }, m.leader["HOME"])
	if err != nil {
		t.Fatal(err)
	}
	m.leaderV = vault.New(paths)
	memberPaths, err := platform.DefaultPaths(func(name string) string { return m.member[name] }, m.member["HOME"])
	if err != nil {
		t.Fatal(err)
	}
	m.memberV = vault.New(standbyPaths(memberPaths))
	key, err := platform.ArbiterKey(paths.ArbiterKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	holder, err := platform.InstanceID(paths.InstanceFile)
	if err != nil {
		t.Fatal(err)
	}
	m.arbiter = startDevArbiter(t, mesh.PublicOf(key))

	if err := m.leaderV.Update(context.Background(), func(st *vault.State) error {
		for i, fill := range []string{"a", "b"} {
			uuid := fmt.Sprintf("acct-%d", i+1)
			st.Upsert(vault.Account{AccountUUID: uuid, Email: fill + "@example.invalid", OAuth: cliOAuth(fill), Identity: cliIdentity(uuid, fill+"@example.invalid")})
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	baton, err := coordinator.MachineArbiter(paths, m.arbiter)
	if err != nil {
		t.Fatal(err)
	}
	baton.Store = m.leaderV
	m.server = &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: m.leaderV, Home: m.leader["HOME"], Renewal: &refresh.Renewal{
			Store: m.leaderV, Renewer: m.upstream, Now: m.now, Gate: coordinator.MachineGate(paths, m.now).Allow,
		}},
		Now: m.now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)), Baton: baton, Holder: holder, LeaseFor: 9 * time.Minute,
		PublicURL: m.arbiter, WaitPoll: 10 * time.Millisecond, WaitFor: 100 * time.Millisecond,
	}
	m.up.Store(true)
	handler := m.server.Handler()
	m.tunnel = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.up.Load() {
			w.WriteHeader(http.StatusBadGateway)

			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(m.tunnel.Close)
	baton.Origin = m.tunnel.URL
	if _, err := m.server.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}

	return m
}

// joined makes the member machine a member, by invite, with account 1.
func (m *twoMachines) joined(t *testing.T) {
	t.Helper()
	code, stdout, stderr := m.at(t, m.leader, "", "team", "invite", "ana", "--accounts", "1,2", "--json")
	if code != exitActed {
		t.Fatalf("team invite exit %d: %s", code, stderr)
	}
	var invite struct{ Invite, Code string }
	if err := json.Unmarshal([]byte(stdout), &invite); err != nil || invite.Invite == "" {
		t.Fatalf("team invite --json = %s (%v)", stdout, err)
	}
	codeFile := filepath.Join(t.TempDir(), "code")
	if err := os.WriteFile(codeFile, []byte(invite.Code), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := m.at(t, m.member, "", "join", "--invite", invite.Invite, "--code-file", codeFile, "--store-file"); code != exitActed {
		t.Fatalf("join exit %d: %s", code, stderr)
	}
}

func (m *twoMachines) read(t *testing.T, store *vault.Store) *vault.State {
	t.Helper()
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}

	return state
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for range 1500 {
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("it never happened: %s", what)
}

// standingBy runs `kyomei standby` on the member machine until the returned
// function stops it, which answers its exit code and stderr.
func (m *twoMachines) standingBy(t *testing.T) func() (int, string) {
	t.Helper()
	for name, value := range m.member {
		t.Setenv(name, value)
	}
	listen := freeLoopback(t)
	ctx, cancel := context.WithCancel(context.Background())
	var stderr lockedBuffer
	ended := make(chan int, 1)
	go func() {
		ended <- runWith(ctx, []string{"standby", "--tunnel-url", "http://" + listen, "--listen", listen, "--check-every", "1s", "--inhibit-sleep=false"}, io.Discard, &stderr, m.deps(""))
	}()
	stopped := false
	stop := func() (int, string) {
		if stopped {
			return -1, stderr.String()
		}
		stopped = true
		cancel()

		return <-ended, stderr.String()
	}
	t.Cleanup(func() { stop() })
	waitUntil(t, "the first copy on the successor", func() bool {
		state, err := m.memberV.Read()

		return err == nil && state.Standby != nil
	})

	return stop
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func freeLoopback(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(nil)
	defer ts.Close()

	return ts.Listener.Addr().String()
}

// The operator names a successor, the coordinator goes, the successor serves,
// the copies are taken back: all of it by the commands.
func TestASecondCoordinatorThroughTheCLI(t *testing.T) {
	m := newTwoMachines(t)
	m.joined(t)

	// It asks, and a no changes nothing.
	if code, _, stderr := m.at(t, m.leader, "n\n", "team", "successor", "ana", "--accounts", "1"); code != exitNothing {
		t.Fatalf("declined: exit %d: %s", code, stderr)
	}
	if m.read(t, m.leaderV).HasSuccessors() {
		t.Fatal("a declined question made a successor")
	}
	if code, _, stderr := m.at(t, m.leader, "y\n", "team", "successor", "ana", "--accounts", "1"); code != exitActed {
		t.Fatalf("team successor exit %d: %s", code, stderr)
	}

	stop := m.standingBy(t)
	if got := len(m.read(t, m.memberV).Accounts); got != 1 {
		t.Fatalf("the successor holds %d logins, want the one named", got)
	}
	code, stdout, _ := m.at(t, m.leader, "", "team", "list")
	if code != exitActed || !strings.Contains(stdout, "successor for [1], copied") {
		t.Errorf("team list exit %d:\n%s", code, stdout)
	}

	// What a successor holds may not leave the vault another way.
	for _, args := range [][]string{
		{"remove", "1"}, {"export", "1", "--out", filepath.Join(t.TempDir(), "x"), "--passphrase-file", passphraseFile(t)}, {"team", "assign", "ana", "--accounts", "2"},
	} {
		if code, _, stderr := m.at(t, m.leader, "", args...); code != exitBlocked || !strings.Contains(stderr, "team successor NAME --remove") {
			t.Errorf("%v with a successor: exit %d: %s", args, code, stderr)
		}
	}

	// The coordinator goes without a word, its lease with it.
	m.up.Store(false)
	if err := m.server.ReleaseBaton(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the successor standing in", func() bool {
		m.shift.Add(int64(time.Minute))
		time.Sleep(200 * time.Millisecond)

		return m.read(t, m.memberV).Baton != nil
	})
	code, stdout, _ = m.at(t, m.member, "", "status")
	if !strings.Contains(stdout, "STANDING IN") {
		t.Errorf("status on the successor, exit %d:\n%s", code, stdout)
	}
	// Meanwhile this machine's own commands renew nothing of it.
	if code, _, stderr := m.at(t, m.leader, "", "renew", "1"); code != exitBlocked {
		t.Errorf("renew while a successor stands in: exit %d: %s", code, stderr)
	}
	if code, _, stderr := m.at(t, m.leader, "", "renew", "2"); code != exitActed {
		t.Errorf("renewing an account nobody else holds: exit %d: %s", code, stderr)
	}

	// And comes back.
	m.up.Store(true)
	client, err := mesh.NewClient(m.arbiter)
	if err != nil {
		t.Fatal(err)
	}
	client.Now = m.now
	if _, err := m.server.TakeRoleBack(context.Background(), client, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	// The copies go; the login they held is spent.
	before, _ := m.upstream.counts()
	code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove")
	if code != exitActed || !strings.Contains(stderr, "the copies ana has are spent") {
		t.Fatalf("taking the copies back: exit %d: %s", code, stderr)
	}
	if after, _ := m.upstream.counts(); after != before+1 {
		t.Errorf("%d renewals to end one copy, want 1", after-before)
	}
	for range 600 {
		if len(m.read(t, m.memberV).Accounts) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code, stderr := stop(); code != exitBlocked || !strings.Contains(stderr, "no longer a successor") {
		t.Errorf("the former successor's service: exit %d: %s", code, stderr)
	}
	if code, _, stderr := m.at(t, m.leader, "", "renew", "1"); code != exitActed {
		t.Errorf("renewing once it is this vault's alone: exit %d: %s", code, stderr)
	}
	if _, reused := m.upstream.counts(); reused != 0 {
		t.Errorf("%d spent refresh token(s) were used again", reused)
	}
}

func TestRevokingASuccessorTakesItsCopiesBackFirst(t *testing.T) {
	m := newTwoMachines(t)
	m.joined(t)
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--accounts", "1", "--yes"); code != exitActed {
		t.Fatalf("team successor exit %d: %s", code, stderr)
	}
	stop := m.standingBy(t)
	if code, _, stderr := m.at(t, m.leader, "", "team", "revoke", "ana", "--keep-badges"); code != exitError || !strings.Contains(stderr, "without --keep-badges") {
		t.Fatalf("--keep-badges for a successor: exit %d: %s", code, stderr)
	}
	code, _, stderr := m.at(t, m.leader, "", "team", "revoke", "ana")
	if code != exitActed || !strings.Contains(stderr, "the copies ana has are spent") {
		t.Fatalf("team revoke exit %d: %s", code, stderr)
	}
	if issued, _ := m.upstream.counts(); issued != 2 {
		t.Errorf("%d renewals for two accounts, want each once", issued)
	}
	waitUntil(t, "the copies deleted from the revoked machine", func() bool { return len(m.read(t, m.memberV).Accounts) == 0 })
	if code, _ := stop(); code != exitBlocked {
		t.Errorf("the revoked machine's service exits %d, want 3", code)
	}
}

func TestASuccessorNeedsAnArbiterAndAPinnedCoordinator(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t, "--store-file")
	code, _, stderr := r.cli(context.Background(), "team", "successor", "ana", "--accounts", "1", "--yes")
	if code != exitError || !strings.Contains(stderr, "needs an arbiter") {
		t.Errorf("a successor without an arbiter: exit %d: %s", code, stderr)
	}
	code, _, stderr = r.cli(context.Background(), "standby", "--tunnel-url", "https://b.example.dev")
	if code != exitError || !strings.Contains(stderr, "join again with an invite") {
		t.Errorf("standby on a machine that joined by address: exit %d: %s", code, stderr)
	}
	if code, _, _ := r.cli(context.Background(), "standby"); code != exitError {
		t.Errorf("standby without --tunnel-url: exit %d", code)
	}
}

// With the arbiter gone for good the operator can still take the copies back.
func TestCopiesAreTakenBackWithoutTheArbiterOnlyByForce(t *testing.T) {
	m := newTwoMachines(t)
	m.joined(t)
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--accounts", "1", "--yes"); code != exitActed {
		t.Fatalf("team successor exit %d: %s", code, stderr)
	}
	if err := m.leaderV.Update(context.Background(), func(st *vault.State) error {
		st.Arbiter = "http://127.0.0.1:1"

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove")
	if code != exitError || !strings.Contains(stderr, "--force") || !m.read(t, m.leaderV).HasSuccessors() {
		t.Fatalf("without the arbiter: exit %d: %s", code, stderr)
	}
	if code, _, stderr = m.at(t, m.leader, "", "team", "successor", "ana", "--remove", "--force"); code != exitActed {
		t.Fatalf("--force: exit %d: %s", code, stderr)
	}
	if m.read(t, m.leaderV).HasSuccessors() {
		t.Error("the successor is still one")
	}
}

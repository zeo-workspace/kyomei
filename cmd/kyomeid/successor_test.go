package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// OfflineRenewer renews nothing: the logins of these tests have hours left.
type OfflineRenewer struct{}

func (OfflineRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	return refresh.Grant{}, refresh.ErrInvalidGrant
}

func pathsOf(t *testing.T, env []string) platform.Paths {
	t.Helper()
	values := map[string]string{}
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	paths, err := platform.DefaultPaths(func(name string) string { return values[name] }, values["HOME"])
	if err != nil {
		t.Fatal(err)
	}

	return paths
}

// kyomeid as the operator runs it, a successor in this process: the daemon is
// stopped, the successor stands in, and the daemon started again takes the
// baton back from it. Then it sleeps through its lease and does it once more,
// without being restarted.
func TestKyomeidTakesTheBatonBackFromItsSuccessor(t *testing.T) {
	ctx := context.Background()
	env := append(machine(t),
		// Nothing here may reach the provider.
		"HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost")
	paths := pathsOf(t, env)
	arbiter := startArbiter(t, arbiterKeyOf(t, env))
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		t.Fatal(err)
	}
	const id = "aaaaaaaaaaaaaaaaaaaaaaaa"
	leader := vault.New(paths)
	var pinned []byte
	if err := leader.Update(ctx, func(st *vault.State) error {
		oauth, err := json.Marshal(map[string]any{
			"accessToken": "sk-ant-oat01-" + strings.Repeat("a", 95), "refreshToken": "sk-ant-ort01-" + strings.Repeat("a", 95),
			"expiresAt": time.Now().Add(8 * time.Hour).UnixMilli(), "scopes": []string{"user:inference"},
		})
		if err != nil {
			return err
		}
		st.Upsert(vault.Account{AccountUUID: "acct-1", Email: "a@example.invalid", OAuth: oauth})
		st.Members = []vault.Member{{ID: id, Name: "ana", Code: "ANA", SignPub: keys.SignPublic(), EncPub: keys.EncPublic(), Accounts: []int{1}}}
		if _, _, err := st.SetSuccessor("ana", []int{1}); err != nil {
			return err
		}
		key, err := st.EnsureCoordinatorKey()
		if err == nil {
			pinned = mesh.PublicOf(key)
		}

		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Without the arbiter it refuses: two machines could renew.
	_, errOut, code := runKyomeid(t, env, "serve", "--listen", freeAddr(t), "--inhibit-sleep=false")
	if code != exitBlocked || !strings.Contains(errOut, "--arbiter") {
		t.Fatalf("no --arbiter with a successor: exit %d, stderr %s; want 3 naming --arbiter", code, errOut)
	}

	serve := func() *exec.Cmd {
		addr := freeAddr(t)
		cmd := exec.Command(kyomeidBinary(t), "serve", "--listen", addr, "--arbiter", arbiter, "--tunnel-url", "http://"+addr,
			"--public-url", arbiter, "--inhibit-sleep=false", "--check-every", "200ms")
		cmd.Env = env
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

		return cmd
	}
	daemon := serve()

	// The successor.
	root := t.TempDir()
	copies := vault.New(platform.Paths{VaultFile: filepath.Join(root, "v.json"), KeyFile: filepath.Join(root, "k")})
	remote := &coordinator.ArbiterBaton{URL: arbiter, Key: keys.Sign, Store: copies, Client: &http.Client{Timeout: 5 * time.Second}}
	server := &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: copies, Home: root, Renewal: &refresh.Renewal{Store: copies, Renewer: OfflineRenewer{}, Now: time.Now}},
		Now:     time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)), Baton: remote, Holder: id, AnswerKey: keys.Sign,
	}
	tunnel := httptest.NewServer(server.Handler())
	t.Cleanup(tunnel.Close)
	remote.Origin = tunnel.URL
	client := func(url string, pub []byte) *mesh.Client {
		c, err := mesh.NewClient(url)
		if err != nil {
			t.Fatal(err)
		}
		c.MemberID, c.Keys, c.CoordinatorPub = id, keys, pub

		return c
	}
	standby := &coordinator.Standby{
		Server: server, Holder: client(arbiter, pinned), Tunnel: client(tunnel.URL, keys.SignPublic()),
		After: 300 * time.Millisecond, Every: 50 * time.Millisecond,
	}
	run, stop := context.WithCancel(ctx)
	ended := make(chan error, 1)
	go func() { ended <- standby.Run(run) }()
	defer func() { stop(); <-ended }()

	holds := func(store *vault.Store) bool {
		state, err := store.Read()

		return err == nil && state.Baton != nil && time.Now().Before(state.Baton.ExpiresAt)
	}
	until := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if done() {
				return
			}
		}
		t.Fatalf("it never happened: %s", what)
	}
	until("the first copy", func() bool {
		state, err := copies.Read()

		return err == nil && state.Standby != nil
	})

	// Stopped for a while.
	_ = daemon.Process.Signal(syscall.SIGTERM)
	_ = daemon.Wait()
	until("the successor standing in", func() bool { return holds(copies) })
	daemon = serve()
	until("the daemon back in its place", func() bool { return holds(leader) && !holds(copies) })

	// Asleep past its lease: the arbiter's lease is ended here rather than
	// waited for.
	_ = daemon.Process.Signal(syscall.SIGSTOP)
	key, err := platform.ArbiterKey(paths.ArbiterKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	state, err := leader.Read()
	if err != nil {
		t.Fatal(err)
	}
	if err := (&coordinator.ArbiterBaton{URL: arbiter, Key: key}).Release(ctx, coordinator.Lease{Epoch: state.Epoch}); err != nil {
		t.Fatal(err)
	}
	until("the successor standing in for a sleeping daemon", func() bool { return holds(copies) })
	_ = daemon.Process.Signal(syscall.SIGCONT)
	until("the daemon back without a restart", func() bool {
		now, err := leader.Read()

		return err == nil && now.Epoch > state.Epoch+1 && holds(leader) && !holds(copies)
	})
}

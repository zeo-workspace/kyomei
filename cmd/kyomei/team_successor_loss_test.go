package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Commands typed while the copies are not what the vault here believes (second
// independent review, 2026-12-24).

// oneWorks answers whether the login of account 1 in store is not spent.
func (m *twoMachines) oneWorks(t *testing.T, store *vault.Store) bool {
	t.Helper()
	account, err := m.read(t, store).Resolve("1")
	if err != nil {
		return false
	}
	tokens, err := credential.ReadTokens(account.OAuth)
	if err != nil {
		t.Fatal(err)
	}
	m.upstream.mu.Lock()
	defer m.upstream.mu.Unlock()

	return !m.upstream.spent[tokens.RefreshToken]
}

// Account 1 is taken back from a successor that is standing in and stays one
// for account 2: the arbiter stops it from renewing account 1 from then on.
func TestAnAccountTakenBackIsNotRenewedThere(t *testing.T) {
	ctx := context.Background()
	m := named(t)
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--accounts", "1,2", "--yes"); code != exitActed {
		t.Fatalf("team successor exit %d: %s", code, stderr)
	}
	m.standingBy(t)
	m.up.Store(false)
	if err := m.server.ReleaseBaton(ctx); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the successor standing in", func() bool {
		m.shift.Add(int64(time.Minute))
		time.Sleep(200 * time.Millisecond)

		return m.read(t, m.memberV).Baton != nil
	})
	// kyomeid is stopped here, so nothing ends the copy yet.
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--accounts", "2", "--yes"); code != exitError || !strings.Contains(stderr, "still has a working login") {
		t.Fatalf("taking account 1 back: exit %d: %s", code, stderr)
	}
	had := m.copyOfOne(t, m.memberV).Version
	two := func() uint64 {
		account, err := m.read(t, m.memberV).Resolve("2")
		if err != nil {
			t.Fatal(err)
		}

		return account.Copy.Version
	}
	hadTwo := two()
	m.shift.Add(int64(8 * time.Hour))
	waitUntil(t, "the successor renewing account 2", func() bool {
		m.shift.Add(int64(time.Minute))
		time.Sleep(200 * time.Millisecond)

		return two() > hadTwo
	})
	if got := m.copyOfOne(t, m.memberV); got.Version != had || !m.oneWorks(t, m.leaderV) {
		t.Errorf("the successor renewed account 1 after it was taken back: %+v", got)
	}

	m.up.Store(true)
	client, err := mesh.NewClient(m.arbiter)
	if err != nil {
		t.Fatal(err)
	}
	client.Now = m.now
	if _, err := m.server.TakeRoleBack(ctx, client, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	m.server.CheckOnce(ctx)
	waitUntil(t, "the successor following again", func() bool { return len(m.read(t, m.memberV).Accounts) == 1 })
	if !m.oneWorks(t, m.leaderV) {
		t.Error("no machine has a working login of account 1 any more")
	}
	m.noReuse(t)
}

// A machine restored from a backup has a key of its own that the arbiter does
// not list. The arbiter answers, so it is not gone, and --force does not go on.
func TestForceDoesNotGoAroundAnArbiterThatAnswers(t *testing.T) {
	m := named(t)
	m.renewedThere(t)
	paths, err := platform.DefaultPaths(func(name string) string { return m.leader[name] }, m.leader["HOME"])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(paths.ArbiterKeyFile); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"ana", "--remove"}, {"ana", "--remove", "--force"}, {"--remove", "--force"}} {
		code, _, stderr := m.at(t, m.leader, "", append([]string{"team", "successor"}, args...)...)
		if code != exitError || !strings.Contains(stderr, "it is not gone; nothing changed") {
			t.Errorf("%v: exit %d: %s", args, code, stderr)
		}
	}
	if state := m.read(t, m.leaderV); !state.HasSuccessors() || state.Arbiter == "" {
		t.Error("the arbiter's refusal was taken for its end")
	}
	// Nor for the copy of a successor that is none any more.
	if err := m.leaderV.Update(context.Background(), func(st *vault.State) error {
		st.Members[0].Successor = nil

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "--remove", "--force"); code != exitError || !strings.Contains(stderr, "the arbiter answers") {
		t.Errorf("--remove --force with an open copy: exit %d: %s", code, stderr)
	}
	if state := m.read(t, m.leaderV); state.Arbiter == "" || len(state.OpenCopies()) != 1 {
		t.Errorf("arbiter %q, open copies %v; want both as they were", state.Arbiter, state.OpenCopies())
	}
	m.noReuse(t)
}

// Another arbiter at the address, or the same one without its memory, is as
// good as none: it takes --force, and then a new start.
func TestForceEndsWhatAnArbiterWithoutMemoryLeft(t *testing.T) {
	ctx := context.Background()
	m := named(t)
	if err := m.leaderV.Update(ctx, func(st *vault.State) error {
		st.ArbiterID = "the one before"

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	epoch := m.read(t, m.leaderV).Epoch
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove"); code != exitError || !strings.Contains(stderr, "lost its memory") {
		t.Fatalf("--remove: exit %d: %s", code, stderr)
	}
	if !m.read(t, m.leaderV).HasSuccessors() {
		t.Fatal("refused, and removed all the same")
	}
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove", "--force"); code != exitActed {
		t.Fatalf("--remove --force: exit %d: %s", code, stderr)
	}
	state := m.read(t, m.leaderV)
	if state.HasSuccessors() || state.Arbiter != "" || state.ArbiterID != "" || len(state.OpenCopies()) != 0 {
		t.Errorf("left: successors %t, arbiter %q (%q), open %v", state.HasSuccessors(), state.Arbiter, state.ArbiterID, state.OpenCopies())
	}
	if state.Epoch <= epoch+1000 {
		t.Errorf("epoch %d after %d: below what a successor may have served under", state.Epoch, epoch)
	}
	m.noReuse(t)
}

// Restored from a backup older than its last renewal, this machine has a spent
// login; that it made the renewal itself does not make the login good.
func TestASuccessorIsNotRemovedAfterARestoreThatNeedsIt(t *testing.T) {
	ctx := context.Background()
	m := named(t)
	stop := m.standingBy(t)
	backup := m.read(t, m.leaderV).Backup(m.now())
	if code, _, stderr := m.at(t, m.leader, "", "renew", "1"); code != exitActed {
		t.Fatalf("renew: %d %s", code, stderr)
	}
	want := m.copyOfOne(t, m.leaderV).Version
	waitUntil(t, "the renewed copy", func() bool { return m.copyOfOne(t, m.memberV).Version == want })
	stop() // the successor's machine is off
	if err := m.leaderV.Update(ctx, func(st *vault.State) error {
		*st = vault.State{Version: st.Version}
		_, _, err := st.RestoreBackup(backup)

		return err
	}); err != nil {
		t.Fatal(err)
	}
	remove := func(when string) {
		t.Helper()
		if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove"); code != exitError || !strings.Contains(stderr, "the only login that works is there") {
			t.Errorf("--remove %s: exit %d: %s", when, code, stderr)
		}
	}
	remove("before kyomeid started")
	if _, err := m.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	remove("after it started")
	if !m.read(t, m.leaderV).HasSuccessors() {
		t.Error("it was removed although it has the only login that works")
	}

	// A login that is spent does not leave this vault as a good one either.
	pass := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pass, []byte("a long passphrase"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.leaderV.Update(ctx, func(st *vault.State) error {
		st.Members = nil

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "one.kyomei")
	if code, _, stderr := m.at(t, m.leader, "", "export", "1", "--out", out, "--passphrase-file", pass); code != exitError || !strings.Contains(stderr, "may be an old one") {
		t.Errorf("export of a spent login: exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused export left a file: %v", err)
	}
	m.noReuse(t)
}

// A successor's answer does not move what the member remembers of its
// coordinator: with an epoch high enough it would end the member's service.
func TestASuccessorsEpochEndsNobodysService(t *testing.T) {
	keys := make([]mesh.MemberKeys, 3)
	for i := range keys {
		var err error
		if keys[i], err = mesh.GenerateMemberKeys(); err != nil {
			t.Fatal(err)
		}
	}
	leader, successor, member := keys[0], keys[1], keys[2]
	epoch, signer := uint64(1)<<62, successor
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := json.Marshal(mesh.BadgesResponse{Epoch: epoch, Version: "x"})
		w.Header().Set(mesh.ProtocolHeader, "2")
		mesh.SetDelegation(w.Header(), mesh.Delegate(leader.Sign, successor.SignPublic(), time.Now().Add(time.Hour)))
		mesh.SignAnswer(w.Header(), signer.Sign, http.StatusOK, r.Header.Get(mesh.NonceHeader), body)
		_, _ = w.Write(body)
	}))
	defer ts.Close()
	client, err := mesh.NewClient(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.MemberID, client.Keys, client.CoordinatorPub = "m", member, leader.SignPublic()
	env := machineEnv(t.TempDir())
	paths, err := platform.DefaultPaths(func(name string) string { return env[name] }, env["HOME"])
	if err != nil {
		t.Fatal(err)
	}
	a := &app{
		paths: paths, now: time.Now, log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		keyring: &coordinator.Keyring{Events: observability.NewEmitter(io.Discard, slog.LevelError), Renewal: &refresh.Renewal{}},
	}
	state := memberState{MemberID: "m", HighestEpoch: 7}
	raw, err := json.Marshal(state)
	if err == nil {
		err = errors.Join(os.MkdirAll(filepath.Dir(paths.MemberFile), 0o700), os.WriteFile(paths.MemberFile, raw, 0o600))
	}
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(who string, want uint64) {
		t.Helper()
		if _, err := a.fetchBadges(context.Background(), client, &state); err != nil {
			t.Errorf("%s: %v", who, err)
		}
		if state.HighestEpoch != want {
			t.Errorf("%s: the highest epoch is %d, want %d", who, state.HighestEpoch, want)
		}
	}
	fetch("the successor", 7)
	epoch, signer = 9, leader
	fetch("the coordinator back", 9)
	epoch, signer = 8, successor
	if _, err := a.fetchBadges(context.Background(), client, &state); !errors.Is(err, errStaleEpoch) {
		t.Errorf("a successor from before the coordinator came back: %v, want errStaleEpoch", err)
	}
}

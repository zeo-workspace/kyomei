package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Taking copies back in the cases where it could lose an account: the
// successor has the only login that works, kyomeid is stopped, or the arbiter
// is gone.

// named is a coordinator whose member ana is the successor for account 1.
func named(t *testing.T) *twoMachines {
	t.Helper()
	m := newTwoMachines(t)
	m.joined(t)
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--accounts", "1", "--yes"); code != exitActed {
		t.Fatalf("team successor exit %d: %s", code, stderr)
	}

	return m
}

func (m *twoMachines) copyOfOne(t *testing.T, store *vault.Store) vault.CopyState {
	t.Helper()
	account, err := m.read(t, store).Resolve("1")
	if err != nil {
		t.Fatal(err)
	}

	return account.Copy
}

// renewedThere has the coordinator go and its successor renew account 1.
func (m *twoMachines) renewedThere(t *testing.T) {
	t.Helper()
	m.standingBy(t)
	had := m.copyOfOne(t, m.memberV).Version
	m.up.Store(false)
	if err := m.server.ReleaseBaton(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the successor standing in", func() bool {
		m.shift.Add(int64(time.Minute))
		time.Sleep(200 * time.Millisecond)

		return m.read(t, m.memberV).Baton != nil
	})
	// The jump may cost it the lease, as a suspended machine's sleep would; it
	// then stands in once more after the usual silence.
	m.shift.Add(int64(8 * time.Hour))
	waitUntil(t, "the successor's renewal", func() bool {
		m.shift.Add(int64(time.Minute))
		time.Sleep(200 * time.Millisecond)

		return m.copyOfOne(t, m.memberV).Version > had
	})
}

func (m *twoMachines) noReuse(t *testing.T) {
	t.Helper()
	if _, reused := m.upstream.counts(); reused != 0 {
		t.Errorf("%d spent refresh token(s) were used again", reused)
	}
}

// kyomeid here is stopped, and the successor renewed: removed now, it would
// take the only login that works with it.
func TestASuccessorWithTheOnlyLoginIsNotRemoved(t *testing.T) {
	m := named(t)
	m.renewedThere(t)
	code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove")
	if code != exitError || !strings.Contains(stderr, "the only login that works is there") {
		t.Fatalf("--remove: exit %d: %s", code, stderr)
	}
	if !m.read(t, m.leaderV).HasSuccessors() {
		t.Fatal("a refused removal removed it here")
	}

	// Refused at the arbiter too: the coordinator takes the login back.
	m.up.Store(true)
	client, err := mesh.NewClient(m.arbiter)
	if err != nil {
		t.Fatal(err)
	}
	client.Now = m.now
	if _, err := m.server.TakeRoleBack(context.Background(), client, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if m.copyOfOne(t, m.leaderV).IsBehind() {
		t.Fatal("the coordinator is back without the login the successor renewed")
	}
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove"); code != exitActed {
		t.Errorf("--remove once the login is here: exit %d: %s", code, stderr)
	}
	m.noReuse(t)
}

// A machine that has to go goes at once, and the operator hears the price.
func TestRevokingASuccessorWithTheOnlyLoginSaysToLogInAgain(t *testing.T) {
	m := named(t)
	m.renewedThere(t)
	code, _, stderr := m.at(t, m.leader, "", "team", "revoke", "ana")
	if code != exitError || !strings.Contains(stderr, "log in again") {
		t.Fatalf("team revoke: exit %d: %s", code, stderr)
	}
	state := m.read(t, m.leaderV)
	if len(state.Members) != 0 || !m.copyOfOne(t, m.leaderV).IsBehind() {
		t.Errorf("members %d, copy %+v; want it gone, and the login here unusable", len(state.Members), m.copyOfOne(t, m.leaderV))
	}
	m.noReuse(t)
}

// kyomeid is stopped, so nothing is renewed when the successor goes: the copy
// it has stays on record until something ends it.
func TestACopyThatIsNotEndedIsNotForgotten(t *testing.T) {
	m := named(t)
	if err := m.server.ReleaseBaton(context.Background()); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := m.at(t, m.leader, "", "team", "successor", "ana", "--remove")
	if code != exitError || !strings.Contains(stderr, "still has a working login") {
		t.Fatalf("--remove with kyomeid stopped: exit %d: %s", code, stderr)
	}
	open := func() int { return len(m.read(t, m.leaderV).OpenCopies()) }
	if open() != 1 {
		t.Fatal("the copy is forgotten although nothing ended it")
	}
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "--remove", "--force"); code != exitError || !strings.Contains(stderr, "start kyomeid with --arbiter") || open() != 1 {
		t.Fatalf("--force while the arbiter answers: exit %d: %s", code, stderr)
	}

	// The arbiter goes for good.
	if err := m.leaderV.Update(context.Background(), func(st *vault.State) error {
		st.Arbiter = "http://127.0.0.1:1"

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := m.upstream.counts()
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "--remove", "--force"); code != exitActed {
		t.Fatalf("--force without the arbiter: exit %d: %s", code, stderr)
	}
	if after, _ := m.upstream.counts(); after != before+1 || open() != 0 || m.read(t, m.leaderV).Arbiter != "" {
		t.Errorf("%d renewals, %d copies open, arbiter %q; want one renewal and nothing left", after-before, open(), m.read(t, m.leaderV).Arbiter)
	}
	if code, _, stderr := m.at(t, m.leader, "", "team", "successor", "--remove", "--force"); code != exitNothing {
		t.Errorf("--force with nothing left to do: exit %d: %s", code, stderr)
	}
	m.noReuse(t)
}

func TestTheSuccessorCommandNeedsToKnowWhom(t *testing.T) {
	m := newTwoMachines(t)
	for _, args := range [][]string{{"--remove"}, {"--accounts", "1"}, {"--force"}, {"ana"}, {"ana", "--accounts", "1", "--force"}} {
		if code, _, stderr := m.at(t, m.leader, "", append([]string{"team", "successor"}, args...)...); code != exitError || !strings.Contains(stderr, "team successor needs") {
			t.Errorf("team successor %v: exit %d: %s", args, code, stderr)
		}
	}
}

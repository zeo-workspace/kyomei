package coordinator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A coordinator restored from a backup, with a successor that may have
// everything since (second independent review, 2026-12-24). The backup may be
// older than a renewal, than the naming, or than both; the login that works may
// then be in one place only, and nothing may delete it or lock it.

// works answers whether the provider still takes the login's refresh token.
func (p *pair) works(t *testing.T, a vault.Account) bool {
	t.Helper()
	p.upstream.mu.Lock()
	defer p.upstream.mu.Unlock()
	_, ok := p.upstream.alive[refreshOf(t, a)]

	return ok
}

// notLost fails unless some machine holds a login of number that works.
func (p *pair) notLost(t *testing.T, number int, machines ...*machine) {
	t.Helper()
	for _, m := range machines {
		for _, a := range m.read(t).Accounts {
			if a.AccountUUID == fmt.Sprintf("acct-%d", number) && p.works(t, a) {
				return
			}
		}
	}
	t.Errorf("the only login of account %d that works is gone from every machine", number)
}

// restores replaces the vault with what a backup makes of an empty one.
func (m *machine) restores(t *testing.T, backup vault.Bundle) {
	t.Helper()
	m.update(t, func(st *vault.State) error {
		*st = vault.State{Version: st.Version}
		_, _, err := st.RestoreBackup(backup)

		return err
	})
}

// comesBack starts the coordinator's kyomeid again.
func (p *pair) comesBack(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p.leader.up.Store(true)
	p.leader.server.lease.Store(nil)
	p.leader.server.named = nil
	if _, err := p.leader.server.TakeRoleBack(ctx, p.reclaimer(t), 5*time.Millisecond); err != nil {
		t.Fatalf("the coordinator coming back: %v", err)
	}
	p.leader.server.CheckOnce(ctx)
}

// renewsNow is a renewal nobody waited for.
func (m *machine) renewsNow(t *testing.T) {
	t.Helper()
	if _, err := m.server.Keyring.Renewal.EnsureFresh(context.Background(), "1", 24*time.Hour); err != nil {
		t.Fatalf("renewing: %v", err)
	}
}

// A backup older than this machine's own renewals: the arbiter's last
// announcement is this machine's, and the login in the backup is spent anyway.
func TestARestoredBackupDoesNotUseALoginThisMachineRenewed(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	backup := p.leader.read(t).Backup(p.clock.Now())
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	p.copied(t)
	p.leader.restores(t, backup)

	// Before kyomeid is there, a command renews nothing; after, neither.
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); !errors.Is(err, refresh.ErrNotRenewable) {
		t.Errorf("a renewal by hand from the backup: %v, want ErrNotRenewable", err)
	}
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	if !p.leader.account(t, 1).Copy.IsBehind() {
		t.Fatalf("the restored login counts as current: %+v", p.leader.account(t, 1).Copy)
	}
	p.leader.server.CheckOnce(ctx)
	p.noReuse(t)
	// The successor has the newer one, and gives it.
	p.copied(t)
	if refreshOf(t, p.leader.account(t, 1)) != refreshOf(t, p.successor.account(t, 1)) || p.leader.account(t, 1).Copy.IsBehind() {
		t.Error("the successor's newer login was not taken")
	}
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Errorf("renewing with it: %v", err)
	}
	p.noReuse(t)
}

// The same with kyomeid at work, which has the baton and will not ask for it
// again: nothing renews the restored login before the next check compared it,
// and then the vault knows that it is an old one.
func TestABackupRestoredUnderARunningCoordinatorIsFoundOut(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	backup := p.leader.read(t).Backup(p.clock.Now())
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	p.copied(t)
	p.leader.update(t, func(st *vault.State) error {
		*st = vault.State{Version: st.Version, Baton: st.Baton}
		_, _, err := st.RestoreBackup(backup)

		return err
	})
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); !errors.Is(err, refresh.ErrNotRenewable) {
		t.Fatalf("renewing the restored login: %v, want ErrNotRenewable", err)
	}
	p.leader.server.CheckOnce(ctx)
	if !p.leader.account(t, 1).Copy.IsBehind() {
		t.Fatalf("the check did not find out that the login is an old one: %+v", p.leader.account(t, 1).Copy)
	}
	p.copied(t)
	if p.leader.account(t, 1).Copy.IsBehind() {
		t.Error("the successor's newer login was not taken")
	}
	p.noReuse(t)
}

// Once every copy is ended the coordinator renews without telling the arbiter,
// which goes on naming the last announcement. A backup taken then is current,
// and restoring it asks for no new login.
func TestABackupTakenAfterTheCopiesEndedIsCurrent(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.names(t, firstSuccessor)
	p.leader.server.CheckOnce(ctx)
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	backup := p.leader.read(t).Backup(p.clock.Now())
	p.leader.restores(t, backup)
	if _, err := p.leader.server.TakeRole(ctx); err != nil {
		t.Fatal(err)
	}
	if got := p.leader.account(t, 1).Copy; got.IsBehind() {
		t.Fatalf("a current login counts as an old one: %+v", got)
	}
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); err != nil {
		t.Errorf("renewing it: %v", err)
	}
	p.noReuse(t)
}

// Told once that the login is an old one, the coordinator does not take it for
// its own unfinished renewal at the second start.
func TestASecondStartAfterARestoreStillKnowsTheLoginIsSpent(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	backup := p.leader.read(t).Backup(p.clock.Now())
	p.leader.renewsNow(t)
	p.copied(t) // the successor has the current login, and goes off
	p.leader.restores(t, backup)
	for start := 1; start <= 2; start++ {
		p.comesBack(t)
		if got := p.leader.account(t, 1).Copy; !got.IsBehind() {
			t.Fatalf("start %d: the spent login counts as current: %+v", start, got)
		}
	}
	p.renewsAsSuccessor(ctx, p.leader)
	p.noReuse(t)
	p.copied(t)
	if !p.works(t, p.leader.account(t, 1)) {
		t.Error("the successor came back and its login was not taken")
	}
}

// While it was gone the successor renewed twice: the version to wait for moves.
func TestAnOldLoginWaitsForTheNewestVersion(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	for range 2 {
		p.successor.up.Store(true)
		p.standby.silentSince = time.Time{}
		p.leader.vanish(t)
		p.takesOver(t)
		p.renewsAsSuccessor(ctx, p.successor)
		p.successor.vanish(t)
		p.successor.server.lease.Store(nil)
		if _, err := p.leader.server.TakeRole(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p.leader.up.Store(true)
	p.copied(t)
	if got := p.leader.account(t, 1); got.Copy.IsBehind() || !p.works(t, got) {
		t.Errorf("the login renewed twice was not taken: %+v", got.Copy)
	}
	p.noReuse(t)
}

// The disk died, the successor stands in and renews, and the backup restored is
// the newest there could be: it opens what the successor gives back.
func TestARestoredCoordinatorGetsTheBatonBack(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	backup := p.leader.read(t).Backup(p.clock.Now())
	p.leader.vanish(t)
	p.takesOver(t)
	p.renewsAsSuccessor(ctx, p.successor)
	p.leader.restores(t, backup)
	p.comesBack(t)
	if got := p.leader.account(t, 1); got.Copy.IsBehind() || !p.works(t, got) {
		t.Errorf("back without the login the successor renewed: %+v", got.Copy)
	}
	p.noReuse(t)
}

// The backup is older than the naming. The coordinator does not know the
// successor, and must not send it the word that deletes the only login.
func TestABackupOlderThanTheNamingDeletesNoLogin(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.names(t, firstSuccessor)
	p.leader.server.CheckOnce(ctx) // that copy is ended
	older := p.leader.read(t).Backup(p.clock.Now())
	unknown := older
	unknown.Team = &vault.TeamSnapshot{Epoch: older.Team.Epoch, CoordinatorKey: older.Team.CoordinatorKey, Arbiter: older.Team.Arbiter, ArbiterID: older.Team.ArbiterID}

	p.names(t, firstSuccessor, 1)
	p.copied(t)
	p.leader.renewsNow(t)
	p.copied(t)
	for name, backup := range map[string]vault.Bundle{"a member, no successor": older, "nobody": unknown} {
		p.leader.restores(t, backup)
		p.comesBack(t)
		if _, err := p.standby.follow(ctx); err != nil {
			t.Fatalf("known as %s: the successor was told %v", name, err)
		}
		p.notLost(t, 1, p.leader, p.successor)
	}

	// Named again, it gives the login.
	p.leader.restores(t, older)
	p.comesBack(t)
	p.names(t, firstSuccessor, 1)
	p.copied(t)
	if !p.works(t, p.leader.account(t, 1)) {
		t.Errorf("named again, the successor's login was not taken: %+v", p.leader.account(t, 1).Copy)
	}
	// With nothing left to wait for, the coordinator's word counts again.
	p.names(t, firstSuccessor)
	p.leader.server.CheckOnce(ctx)
	if _, err := p.standby.follow(ctx); !errors.Is(err, ErrNotSuccessor) {
		t.Errorf("removed for good: %v, want ErrNotSuccessor", err)
	}
	p.noReuse(t)
}

// It happens while the successor waits for the next change: the refusal of that
// question does not delete anything, whichever the coordinator knows it as.
func TestARestoreWhileTheSuccessorWaitsDeletesNoLogin(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	p.names(t, firstSuccessor)
	p.leader.server.CheckOnce(ctx)
	backup := p.leader.read(t).Backup(p.clock.Now())
	backup.Team.Members = nil
	p.names(t, firstSuccessor, 1)
	p.copied(t)
	p.leader.renewsNow(t)

	ended := make(chan error, 1)
	go func() {
		_, err := p.standby.follow(ctx)
		ended <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); refreshOf(t, p.successor.account(t, 1)) != refreshOf(t, p.leader.account(t, 1)); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the successor does not follow")
		}
	}
	time.Sleep(10 * time.Millisecond) // it asks to be told of the next change
	p.leader.restores(t, backup)
	if err := <-ended; err != nil {
		t.Fatalf("the successor was told %v", err)
	}
	p.notLost(t, 1, p.leader, p.successor)
}

// The backup knows the successor for another account only, under a number that
// the login it does not know of has at the successor.
func TestABackupThatKnowsLessOfASuccessorDeletesNoLogin(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.names(t, firstSuccessor)
	p.leader.server.CheckOnce(ctx)
	p.names(t, firstSuccessor, 2)
	p.leader.server.CheckOnce(ctx)
	backup := p.leader.read(t).Backup(p.clock.Now())
	slices.Reverse(backup.Accounts) // account 2 comes back as number 1
	p.names(t, firstSuccessor, 1, 2)
	p.copied(t)
	p.leader.renewsNow(t)
	p.copied(t)

	p.leader.restores(t, backup)
	p.comesBack(t)
	p.copied(t)
	p.notLost(t, 1, p.leader, p.successor)
	numbers := map[int]bool{}
	for _, a := range p.successor.read(t).Accounts {
		numbers[a.Number] = true
	}
	if len(numbers) != 2 {
		t.Errorf("the successor's accounts share a number: %v", numbers)
	}

	// It stands in, and the coordinator gets the baton back although one of the
	// copies there is of an account it does not know to be there.
	p.leader.vanish(t)
	p.takesOver(t)
	p.comesBack(t)
	p.notLost(t, 1, p.leader, p.successor)
	p.noReuse(t)
}

// A login typed in here and backed up before the arbiter heard of it, or an
// account just named again: the login in the backup is the current one.
func TestABackupBeforeTheAnnouncementIsCurrent(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, p *pair){
		"a new login": func(t *testing.T, p *pair) {
			p.leader.update(t, func(st *vault.State) error {
				st.Upsert(p.upstream.account(t, 1, 8*time.Hour))

				return nil
			})
		},
		"named again": func(t *testing.T, p *pair) {
			p.names(t, firstSuccessor)
			p.leader.server.CheckOnce(context.Background())
			p.names(t, firstSuccessor, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			p.copied(t)
			change(t, p)
			current := refreshOf(t, p.leader.account(t, 1))
			p.leader.restores(t, p.leader.read(t).Backup(p.clock.Now()))
			p.comesBack(t)
			p.copied(t)
			if got := p.leader.account(t, 1); got.Copy.IsBehind() || refreshOf(t, got) != current {
				t.Errorf("the current login is locked, or replaced by an old copy: %+v", got.Copy)
			}
			p.leader.renewsNow(t)
			p.noReuse(t)
		})
	}
}

// The announcement of a restored login is not made before it was compared: one
// whose answer is lost would leave the login under a version nobody has.
func TestARestoredLoginIsNotAnnouncedBeforeItIsCompared(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	p.copied(t)
	backup := p.leader.read(t).Backup(p.clock.Now())
	p.leader.update(t, func(st *vault.State) error {
		*st = vault.State{Version: st.Version, Baton: st.Baton}
		_, _, err := st.RestoreBackup(backup)

		return err
	})
	if _, err := p.leader.server.Keyring.Renewal.EnsureFresh(ctx, "1", 24*time.Hour); !errors.Is(err, refresh.ErrNotRenewable) {
		t.Fatalf("renewing before the comparison: %v, want ErrNotRenewable", err)
	}
	roster, err := p.leader.arbiter.Roster(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v := roster.Versions[0].Version; v != backup.Accounts[0].CopyVersion {
		t.Errorf("the arbiter heard of version %d, the login is of version %d", v, backup.Accounts[0].CopyVersion)
	}
	if p.leader.server.CheckOnce(ctx); p.leader.account(t, 1).Copy.Restored {
		t.Fatal("the check compared nothing")
	}
	p.leader.renewsNow(t)
	p.noReuse(t)
}

// A backup from before anybody was named, restored after a successor renewed:
// without the arbiter nobody could tell that its login is spent.
func TestALoginFromBeforeTheNamingNeedsTheArbiter(t *testing.T) {
	ctx := context.Background()
	p := newPair(t)
	before := p.leader.read(t)
	before.FindMember(firstSuccessor).Successor = nil
	for i := range before.Accounts {
		before.Accounts[i].Copy = vault.CopyState{}
	}
	backup := before.Backup(p.clock.Now())
	p.copied(t)
	p.leader.renewsNow(t)
	p.copied(t)
	p.leader.vanish(t)
	p.leader.restores(t, backup)
	alone := &Server{Keyring: p.leader.server.Keyring, Now: p.clock.Now, Log: p.leader.server.Log, Holder: "leader"}
	if _, err := alone.TakeRole(ctx); !errors.Is(err, ErrNeedsArbiter) {
		t.Errorf("starting without the arbiter: %v, want ErrNeedsArbiter", err)
	}
	p.comesBack(t)
	if got := p.leader.account(t, 1).Copy; !got.IsBehind() {
		t.Errorf("with the arbiter, the spent login counts as current: %+v", got)
	}
	p.renewsAsSuccessor(ctx, p.leader)
	p.noReuse(t)
}

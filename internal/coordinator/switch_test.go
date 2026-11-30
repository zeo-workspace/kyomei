package coordinator

// Story 003, task 2.3 -- Keyring.Switch end to end: renew, lock, run, record
// (R2.1, R2.2, R2.4, R2.5, R3.6, R5.3, R5.4, R6.1, R6.3).
//
// Contract under test (design.md):
//
//	func (k *Keyring) Switch(ctx context.Context, ref string, target platform.ClaudeTarget) (Switched, error)
//	type Switched struct { Account int; Adopted *int; AlreadyActive bool }
//	ErrDeliveryNotRecorded, platform.ErrLockTimeout
//
// The target is the host layout of a sandbox home; lock 3 is ~/.claude.json.lock.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
)

type switchOutcome struct {
	got Switched
	err error
}

func startSwitch(sf *switchFixture, ctx context.Context, ref string) <-chan switchOutcome {
	done := make(chan switchOutcome, 1)
	go func() {
		got, err := sf.keyring.Switch(ctx, ref, sf.target)
		done <- switchOutcome{got, err}
	}()

	return done
}

func pathExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// First switch adopts the host's own login; the second archives nothing;
// switching back restores the adopted account (decision 2, R3.1, R6.1).
func TestKeyringSwitchAdoptsThenSwitchesBackAndForth(t *testing.T) {
	sf := newSwitchFixture(t)
	a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	sf.recordDelivery(t, "/jail/claude", a.Number)
	sf.writeHost(t, hostCreds(fullOAuth("x", testNow.Add(3*time.Hour))), hostGlobal(identityOf("acct-x", "x@example.invalid")))
	ctx := context.Background()

	first, err := sf.keyring.Switch(ctx, "a@example.invalid", sf.target)
	if err != nil {
		t.Fatal(err)
	}
	x := accountByUUID(sf.state(t), "acct-x")
	if x == nil {
		t.Fatal("the first switch did not adopt the host's own login")
	}
	if first.Account != a.Number || first.Adopted == nil || *first.Adopted != x.Number || first.AlreadyActive {
		t.Errorf("first switch = {Account:%d Adopted:%v AlreadyActive:%v}, want {%d %d false}",
			first.Account, intOrNil(first.Adopted), first.AlreadyActive, a.Number, x.Number)
	}
	if got := liveTokens(t, sf.credsPath()); got.AccessToken != token("sk-ant-oat01-", "a") || got.RefreshToken != "" {
		t.Error("the host does not hold account A's badge after the first switch")
	}
	if got := deliveriesTo(sf.state(t), sf.target.ConfigDir); len(got) != 1 || got[0] != a.Number {
		t.Errorf("host deliveries = %v, want [%d] recorded under %s (R6.1)", got, a.Number, sf.target.ConfigDir)
	}

	accountsAfterFirst := len(sf.state(t).Accounts)
	back, err := sf.keyring.Switch(ctx, fmt.Sprint(x.Number), sf.target)
	if err != nil {
		t.Fatal(err)
	}
	if back.Account != x.Number || back.Adopted != nil || back.AlreadyActive {
		t.Errorf("switch back = {Account:%d Adopted:%v AlreadyActive:%v}, want {%d <nil> false}",
			back.Account, intOrNil(back.Adopted), back.AlreadyActive, x.Number)
	}
	if got := liveTokens(t, sf.credsPath()); got.AccessToken != token("sk-ant-oat01-", "x") || got.RefreshToken != "" {
		t.Error("switching back did not restore the adopted account's access token as a badge")
	}
	st := sf.state(t)
	if len(st.Accounts) != accountsAfterFirst {
		t.Errorf("switching away from a badge changed the slot count: %d -> %d", accountsAfterFirst, len(st.Accounts))
	}
	if got := deliveriesTo(st, sf.target.ConfigDir); len(got) != 1 || got[0] != x.Number {
		t.Errorf("host deliveries = %v, want the host delivery moved to [%d]", got, x.Number)
	}
	if got := deliveriesTo(st, "/jail/claude"); len(got) != 1 || got[0] != a.Number {
		t.Errorf("jail deliveries = %v: moving the host delivery touched account A's other deliveries", got)
	}
	noTokenIn(t, "the event stream", sf.events.String())
}

// R2.1 and the lock ORDER, observed from outside. Hostile halves: with lock 1
// held by someone else, kyomei must not take 2 or 3 out of order; with lock 3
// held -- at ~/.claude.json.lock, beside the global config -- the switch must
// wait for it, not write under a lock Claude Code does not know.
func TestKeyringSwitchTakesTheHostLocksInOrder(t *testing.T) {
	t.Run("lock 1 held: nothing else is taken and nothing is read or written", func(t *testing.T) {
		sf, acc := switchPair(t)
		locks := sf.lockPaths()
		if err := os.Mkdir(locks[0], 0o700); err != nil {
			t.Fatal(err)
		}
		snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done := startSwitch(sf, ctx, fmt.Sprint(acc.b.Number))

		sawLater := false
		for deadline := time.Now().Add(1 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if pathExists(locks[1]) || pathExists(locks[2]) {
				sawLater = true
			}
		}
		requireUnchanged(t, "while lock 1 was held by another process", snap)
		_ = os.Remove(locks[0])
		out := <-done

		if sawLater {
			t.Error("lock 2 or 3 was taken while lock 1 was still held by another process")
		}
		if out.err != nil {
			t.Fatalf("the switch failed once lock 1 was released: %v", out.err)
		}
		if liveTokens(t, sf.credsPath()).AccessToken != token("sk-ant-oat01-", "b") {
			t.Error("the switch did not complete once lock 1 was released")
		}
	})

	t.Run("lock 3 held: locks 1 and 2 are held and the files wait", func(t *testing.T) {
		sf, acc := switchPair(t)
		locks := sf.lockPaths()
		if err := os.Mkdir(locks[2], 0o700); err != nil {
			t.Fatal(err)
		}
		snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done := startSwitch(sf, ctx, fmt.Sprint(acc.b.Number))

		heldOneAndTwo := false
		for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if pathExists(locks[0]) && pathExists(locks[1]) {
				heldOneAndTwo = true
			}
		}
		requireUnchanged(t, "while ~/.claude.json.lock was held by another process", snap)
		_ = os.Remove(locks[2])
		out := <-done

		if !heldOneAndTwo {
			t.Error("locks 1 and 2 were never both held while waiting on lock 3")
		}
		if out.err != nil {
			t.Fatalf("the switch failed once lock 3 was released: %v", out.err)
		}
		// R2.2: every lock released at the end.
		for i, l := range locks {
			if pathExists(l) {
				t.Errorf("lock %d (%s) left behind after the switch", i+1, l)
			}
		}
	})
}

// R3.6, hostile: Claude Code renews the host login while kyomei waits for
// lock 1. The archive must hold the RENEWED refresh token -- the one read
// after the locks -- never the one an earlier read saw, which is now consumed.
func TestKeyringSwitchArchivesTheLoginAsReadUnderTheLocks(t *testing.T) {
	sf := newSwitchFixture(t)
	a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	identityX := identityOf("acct-x", "x@example.invalid")
	sf.writeHost(t, hostCreds(fullOAuth("x", testNow.Add(1*time.Hour))), hostGlobal(identityX))
	lockOne := sf.lockPaths()[0]
	if err := os.Mkdir(lockOne, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := startSwitch(sf, ctx, fmt.Sprint(a.Number))

	time.Sleep(400 * time.Millisecond)
	// Claude Code, holding lock 1, renews: a new access AND refresh token.
	writeJSON(t, sf.credsPath(), hostCreds(fullOAuth("y", testNow.Add(8*time.Hour))))
	_ = os.Remove(lockOne)
	out := <-done

	if out.err != nil {
		t.Fatal(out.err)
	}
	x := accountByUUID(sf.state(t), "acct-x")
	if x == nil {
		t.Fatal("the host login was not adopted")
	}
	if got := vaultTokens(t, x).RefreshToken; got != token("sk-ant-ort01-", "y") {
		t.Error("the vault archived the refresh token read BEFORE the locks; the renewed one was lost (I-4)")
	}
}

// LockObservingRenewer stands in for the token endpoint and records whether
// any of the host's locks existed while it was called (R2.5).
type LockObservingRenewer struct {
	locks   []string
	inner   *CountingRenewer
	sawLock atomic.Bool
}

func (r *LockObservingRenewer) Renew(ctx context.Context, rt string) (refresh.Grant, error) {
	for _, l := range r.locks {
		if pathExists(l) {
			r.sawLock.Store(true)
		}
	}

	return r.inner.Renew(ctx, rt)
}

// R5.3, R2.5: under 30 minutes left, the account is renewed -- before any lock.
func TestKeyringSwitchRenewsBeforeTakingTheLocks(t *testing.T) {
	sf := newSwitchFixture(t)
	a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	b := sf.seed(t, "acct-b", "b@example.invalid", "b", 20*time.Minute)
	sf.writeHost(t, hostCreds(badgeOf(t, a.OAuth)), hostGlobal(a.Identity))
	observer := &LockObservingRenewer{locks: sf.lockPaths(), inner: &CountingRenewer{}}
	sf.keyring.Renewal.Renewer = observer

	if _, err := sf.keyring.Switch(context.Background(), fmt.Sprint(b.Number), sf.target); err != nil {
		t.Fatal(err)
	}
	if observer.inner.calls.Load() != 1 {
		t.Fatalf("renewals = %d, want 1 for an account with 20 minutes left", observer.inner.calls.Load())
	}
	if observer.sawLock.Load() {
		t.Error("the renewal ran while a Claude Code lock was held (R2.5)")
	}
	renewed := vaultTokens(t, accountByUUID(sf.state(t), "acct-b"))
	if got := liveTokens(t, sf.credsPath()); got.AccessToken != renewed.AccessToken || got.ExpiresAtMillis != renewed.ExpiresAtMillis {
		t.Error("the host received the stale badge, not the renewed one")
	}
}

// FailingRenewer stands in for a token endpoint that refuses.
type FailingRenewer struct{}

func (FailingRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	return refresh.Grant{}, errors.New("synthetic upstream failure")
}

// ShortGrantRenewer stands in for an endpoint that answers with a token that
// is already under the 30-minute floor.
type ShortGrantRenewer struct{}

func (ShortGrantRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	return refresh.Grant{
		AccessToken:  token("sk-ant-oat01-", "s"),
		RefreshToken: token("sk-ant-ort01-", "s"),
		ExpiresAt:    testNow.Add(10 * time.Minute),
	}, nil
}

// R5.4: a renewal that fails, or leaves under 30 minutes, leaves both host
// files byte-identical.
func TestKeyringSwitchLeavesTheHostUntouchedWhenRenewalFails(t *testing.T) {
	for name, renewer := range map[string]refresh.Renewer{
		"the endpoint refuses":              FailingRenewer{},
		"the renewed token is under 30 min": ShortGrantRenewer{},
	} {
		t.Run(name, func(t *testing.T) {
			sf := newSwitchFixture(t)
			a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
			b := sf.seed(t, "acct-b", "b@example.invalid", "b", 20*time.Minute)
			sf.writeHost(t, hostCreds(badgeOf(t, a.OAuth)), hostGlobal(a.Identity))
			sf.keyring.Renewal.Renewer = renewer
			snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())

			if _, err := sf.keyring.Switch(context.Background(), fmt.Sprint(b.Number), sf.target); err == nil {
				t.Fatal("the switch succeeded although the account could not be made fresh enough")
			}
			requireUnchanged(t, "after a failed renewal", snap)
			for _, l := range sf.lockPaths() {
				if pathExists(l) {
					t.Errorf("lock %s exists after a failure before the locks", l)
				}
			}
		})
	}
}

// R2.4: a lock held past the wait is ErrLockTimeout (exit 3), nothing written,
// kyomei's own locks released, the other holder's lock intact.
func TestKeyringSwitchTimesOutOnAHeldLock(t *testing.T) {
	sf, acc := switchPair(t)
	locks := sf.lockPaths()
	if err := os.Mkdir(locks[1], 0o700); err != nil {
		t.Fatal(err)
	}
	snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	_, err := sf.keyring.Switch(ctx, fmt.Sprint(acc.b.Number), sf.target)
	if !errors.Is(err, platform.ErrLockTimeout) {
		t.Fatalf("err = %v, want platform.ErrLockTimeout", err)
	}
	requireUnchanged(t, "after a lock timeout", snap)
	if pathExists(locks[0]) || pathExists(locks[2]) {
		t.Error("a lock kyomei took was left behind after the timeout")
	}
	if !pathExists(locks[1]) {
		t.Error("the other holder's lock 2 was removed")
	}
}

// R2.2 on the failure path, and R3.4 end to end: an unknown host badge is
// refused, nothing is written, every lock is released.
func TestKeyringSwitchRefusesAnUnknownBadgeAndReleasesTheLocks(t *testing.T) {
	sf, acc := switchPair(t)
	sf.writeHost(t,
		hostCreds(badgeOAuth(token("sk-ant-oat01-", "w"), testNow.Add(2*time.Hour))),
		hostGlobal(identityOf("acct-unknown-9", "intruder@example.invalid")))
	snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())

	_, err := sf.keyring.Switch(context.Background(), fmt.Sprint(acc.b.Number), sf.target)
	if !errors.Is(err, ErrUnknownBadge) {
		t.Fatalf("err = %v, want ErrUnknownBadge", err)
	}
	requireUnchanged(t, "after refusing an unknown badge", snap)
	for i, l := range sf.lockPaths() {
		if pathExists(l) {
			t.Errorf("lock %d (%s) left behind after a refused switch", i+1, l)
		}
	}
	if got := deliveriesTo(sf.state(t), sf.target.ConfigDir); len(got) != 0 {
		t.Errorf("a refused switch recorded a host delivery: %v", got)
	}
}

// R6.3 and Reviewer M3: the host was written but the delivery record could not
// be stored -> ErrDeliveryNotRecorded (exit 1, never exit 3); re-running the
// same switch takes the already-active path and records it.
func TestKeyringSwitchReportsAnUnrecordedDeliveryAndARerunRepairsIt(t *testing.T) {
	sf, acc := switchPair(t)
	keyFile := filepath.Join(sf.root, "cfg", "key")
	// After the first rename the vault key becomes readable by others, which
	// the vault refuses: every vault write from here on fails.
	sf.keyring.betweenRenames = func() { _ = os.Chmod(keyFile, 0o644) }

	_, err := sf.keyring.Switch(context.Background(), fmt.Sprint(acc.b.Number), sf.target)
	if !errors.Is(err, ErrDeliveryNotRecorded) {
		t.Fatalf("err = %v, want ErrDeliveryNotRecorded", err)
	}
	if errors.Is(err, platform.ErrLockTimeout) {
		t.Error("an unrecorded delivery reads as a lock timeout, which the CLI maps to exit 3")
	}
	if !strings.Contains(err.Error(), fmt.Sprint(acc.b.Number)) {
		t.Errorf("err = %v, want it to name account %d", err, acc.b.Number)
	}
	if liveTokens(t, sf.credsPath()).AccessToken != token("sk-ant-oat01-", "b") {
		t.Fatal("the host was not switched although the error says the switch landed")
	}

	sf.keyring.betweenRenames = nil
	if err := os.Chmod(keyFile, 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := sf.keyring.Switch(context.Background(), fmt.Sprint(acc.b.Number), sf.target)
	if err != nil {
		t.Fatal(err)
	}
	if !again.AlreadyActive {
		t.Error("the re-run did not take the already-active path")
	}
	if got := deliveriesTo(sf.state(t), sf.target.ConfigDir); len(got) != 1 || got[0] != acc.b.Number {
		t.Errorf("host deliveries after the re-run = %v, want [%d]", got, acc.b.Number)
	}
}

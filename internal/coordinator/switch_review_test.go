package coordinator

// Story 003, tasks 2.2/2.3 -- regressions for the tech review's findings
// (.draft/reports/2.2-2.3-tech-review.md): what "already active" must not
// mean, an unrecorded delivery that must not read as a lock timeout, and locks
// that must not outlive a panic.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// 2.2-M1: the host holds account B's FULL login -- its access token is the
// vault's -- so the token alone would call it active. Its refresh token must
// still leave the host.
func TestSwitchLockedAFullCredentialWithTheSameTokenIsNotAlreadyActive(t *testing.T) {
	sf, acc := switchPair(t)
	sf.writeHost(t, hostCreds(acc.b.OAuth), hostGlobal(acc.b.Identity))

	got, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyActive {
		t.Error("a full credential was taken for an already-active badge")
	}
	if tokens := liveTokens(t, sf.credsPath()); tokens.RefreshToken != "" {
		t.Error("the host still holds a refresh token: two copies of a single-use token")
	}
}

// 2.2-L1: a switch stopped between its renames left B's badge beside A's
// identity. The re-run must write the identity, not answer "already active".
func TestSwitchLockedAStaleIdentityIsNotAlreadyActive(t *testing.T) {
	sf, acc := switchPair(t)
	sf.writeHost(t, hostCreds(badgeOf(t, acc.b.OAuth)), hostGlobal(acc.a.Identity))

	got, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyActive {
		t.Error("a host with the incoming badge and another account's identity was called already active")
	}
	if !sameJSON(t, readDoc(t, sf.globalPath())["oauthAccount"], acc.b.Identity) {
		t.Error("the re-run left the outgoing account's identity in the global config")
	}
}

// 2.3-M3: the host was written and the delivery record then timed out on the
// vault lock. That is ErrDeliveryNotRecorded and must never read as
// platform.ErrLockTimeout, which the CLI maps to exit 3, "nothing happened".
func TestKeyringSwitchAnUnrecordedDeliveryIsNeverALockTimeout(t *testing.T) {
	sf, acc := switchPair(t)
	vaultLock := filepath.Join(sf.root, "data", "v.json.lock")
	sf.keyring.betweenRenames = func() { _ = os.Mkdir(vaultLock, 0o700) }
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	_, err := sf.keyring.Switch(ctx, fmt.Sprint(acc.b.Number), sf.target)
	if !errors.Is(err, ErrDeliveryNotRecorded) {
		t.Fatalf("err = %v, want ErrDeliveryNotRecorded", err)
	}
	if errors.Is(err, platform.ErrLockTimeout) {
		t.Error("an unrecorded delivery reads as a lock timeout although the host was switched")
	}
	if liveTokens(t, sf.credsPath()).AccessToken != token("sk-ant-oat01-", "b") {
		t.Error("the host was not switched")
	}
}

// 2.3-L2: a panic inside the locked section releases every host lock.
func TestKeyringSwitchReleasesTheLocksOnAPanic(t *testing.T) {
	sf, acc := switchPair(t)
	sf.keyring.betweenRenames = func() { panic("synthetic stop") }

	func() {
		defer func() {
			if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "synthetic stop") {
				panic(r)
			}
		}()
		_, _ = sf.keyring.Switch(context.Background(), fmt.Sprint(acc.b.Number), sf.target)
	}()

	for i, l := range sf.lockPaths() {
		if pathExists(l) {
			t.Errorf("lock %d (%s) left behind after a panic", i+1, l)
		}
	}
}

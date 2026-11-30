package coordinator

// Story 003, task 2.2 -- switchLocked, steps 2-7 with the locks already held
// (R3.6, R4.1-R4.7, R5.2; Q12).
//
// Contract under test (tasks.md 2.2, design.md):
//
//	func (k *Keyring) switchLocked(ctx context.Context, target platform.ClaudeTarget,
//	    incoming vault.Account) (Switched, error)
//
// and the test hook between the two renames: an unexported `betweenRenames
// func()` field on Keyring, nil in production, called after .credentials.json
// is renamed into place and before the global config is.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/vault"
)

// switchPair is the common start: accounts A (#1) and B (#2) in the vault,
// the host holding A's badge and A's identity.
func switchPair(t *testing.T) (*switchFixture, accountPair) {
	t.Helper()
	sf := newSwitchFixture(t)
	a := sf.seed(t, "acct-a", "a@example.invalid", "a", 8*time.Hour)
	b := sf.seed(t, "acct-b", "b@example.invalid", "b", 8*time.Hour)
	sf.writeHost(t, hostCreds(badgeOf(t, a.OAuth)), hostGlobal(a.Identity))

	return sf, accountPair{a: a, b: b}
}

type accountPair struct{ a, b vault.Account }

func TestSwitchLockedWritesTheIncomingBadgeAndKeepsEveryOtherKey(t *testing.T) {
	sf, acc := switchPair(t)
	credsBefore := readDoc(t, sf.credsPath())
	globalBefore := readDoc(t, sf.globalPath())

	got, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyActive {
		t.Error("AlreadyActive = true for a switch to a different account")
	}

	// R4.1: the incoming access token, and the refreshToken KEY absent.
	block := liveBlock(t, sf.credsPath())
	if !sameJSON(t, block, badgeOf(t, acc.b.OAuth)) {
		t.Error("the host claudeAiOauth block is not account B's badge")
	}
	if hasKey(t, block, "refreshToken") {
		t.Error("the host block carries a refreshToken key (I-2): it must be absent, not blank")
	}
	raw, _ := os.ReadFile(sf.credsPath())
	if strings.Contains(string(raw), token("sk-ant-ort01-", "b")) {
		t.Fatal("account B's refresh token reached the host file")
	}

	// R4.2: every other key of .credentials.json, mcpOAuth included, unchanged.
	credsAfter := readDoc(t, sf.credsPath())
	if len(credsAfter) != len(credsBefore) {
		t.Errorf("credentials keys: %v before, %v after", credsBefore.Keys(), credsAfter.Keys())
	}
	for _, key := range credsBefore.Keys() {
		if key == credential.AccountKey {
			continue
		}
		if !sameJSON(t, credsAfter[key], credsBefore[key]) {
			t.Errorf("credentials key %q changed across the switch (I-1)", key)
		}
	}

	// R4.3: oauthAccount replaced, every other global key unchanged.
	globalAfter := readDoc(t, sf.globalPath())
	if !sameJSON(t, globalAfter[credential.IdentityKey], acc.b.Identity) {
		t.Error("the global config's oauthAccount is not account B's identity")
	}
	if len(globalAfter) != len(globalBefore) {
		t.Errorf("global config keys: %v before, %v after", globalBefore.Keys(), globalAfter.Keys())
	}
	for _, key := range globalBefore.Keys() {
		if key == credential.IdentityKey {
			continue
		}
		if !sameJSON(t, globalAfter[key], globalBefore[key]) {
			t.Errorf("global config key %q changed across the switch (I-8)", key)
		}
	}
	if _, err := os.Stat(filepath.Join(sf.home, ".claude", ".claude.json")); !os.IsNotExist(err) {
		t.Error("an identity file was written inside ~/.claude, where the host's Claude Code never reads it")
	}
}

// R4.4: each file is replaced by a rename of a temporary file in its own
// directory -- a new inode -- and no temporary file is left behind.
func TestSwitchLockedReplacesEachFileByRename(t *testing.T) {
	sf, acc := switchPair(t)
	before := map[string]os.FileInfo{}
	for _, p := range []string{sf.credsPath(), sf.globalPath()} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		before[p] = info
	}

	if _, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b); err != nil {
		t.Fatal(err)
	}

	for p, old := range before {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(old, info) {
			t.Errorf("%s was rewritten in place, not replaced by a rename (I-5)", p)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %o, want 0600", p, info.Mode().Perm())
		}
		leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".kyomei-*"))
		if len(leftovers) != 0 {
			t.Errorf("temporary files left beside %s: %v", p, leftovers)
		}
	}
}

// R5.2 at this layer, decided under the locks. Hostile half first: a live
// badge whose token is ONE CHARACTER off the incoming one is not "already
// active" and must be replaced.
func TestSwitchLockedIsAlreadyActiveOnlyForTheExactToken(t *testing.T) {
	t.Run("a near-identical token is replaced", func(t *testing.T) {
		sf, acc := switchPair(t)
		tokenB := token("sk-ant-oat01-", "b")
		near := tokenB[:len(tokenB)-1] + "c"
		sf.recordDelivery(t, sf.target.ConfigDir, acc.b.Number)
		sf.writeHost(t, hostCreds(badgeOAuth(near, testNow.Add(2*time.Hour))), hostGlobal(acc.b.Identity))

		got, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
		if err != nil {
			t.Fatal(err)
		}
		if got.AlreadyActive {
			t.Error("a token one character off was taken for the incoming account's token")
		}
		if liveTokens(t, sf.credsPath()).AccessToken != tokenB {
			t.Error("the near-identical badge was left in place")
		}
	})

	t.Run("the exact token writes nothing", func(t *testing.T) {
		sf, acc := switchPair(t)
		sf.writeHost(t, hostCreds(badgeOf(t, acc.b.OAuth)), hostGlobal(acc.b.Identity))
		snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())
		infoBefore, _ := os.Stat(sf.credsPath())

		got, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
		if err != nil {
			t.Fatal(err)
		}
		if !got.AlreadyActive {
			t.Error("AlreadyActive = false although the host already holds B's current access token")
		}
		requireUnchanged(t, "already active", snap)
		if infoAfter, _ := os.Stat(sf.credsPath()); !os.SameFile(infoBefore, infoAfter) {
			t.Error(".credentials.json was replaced although nothing changed")
		}
	})
}

// R3.1 + the order: the outgoing full credential is in the vault before the
// host is written, and the host then holds no refresh token at all.
func TestSwitchLockedArchivesTheHostLoginBeforeWriting(t *testing.T) {
	sf, acc := switchPair(t)
	hostLogin := fullOAuth("x", testNow.Add(3*time.Hour))
	sf.writeHost(t, hostCreds(hostLogin), hostGlobal(identityOf("acct-x", "x@example.invalid")))

	got, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
	if err != nil {
		t.Fatal(err)
	}
	x := accountByUUID(sf.state(t), "acct-x")
	if x == nil {
		t.Fatal("the host's own login was not adopted into the vault")
	}
	if vaultTokens(t, x).RefreshToken != token("sk-ant-ort01-", "x") {
		t.Error("the adopted slot does not hold the host's refresh token")
	}
	if got.Adopted == nil || *got.Adopted != x.Number {
		t.Errorf("Switched.Adopted = %v, want %d", intOrNil(got.Adopted), x.Number)
	}
	raw, _ := os.ReadFile(sf.credsPath())
	if strings.Contains(string(raw), "sk-ant-ort01-") {
		t.Error("the host file still holds a refresh token after the switch: two copies")
	}
}

// Error Handling: a vault write that fails after the archive decision aborts
// before any host write.
func TestSwitchLockedLeavesTheHostUntouchedWhenTheArchiveCannotBeStored(t *testing.T) {
	sf, acc := switchPair(t)
	sf.writeHost(t, hostCreds(fullOAuth("x", testNow.Add(3*time.Hour))), hostGlobal(identityOf("acct-x", "x@example.invalid")))
	snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())
	// Another kyomei holds the vault lock and keeps it: the archive cannot be
	// written within the deadline.
	vaultLock := filepath.Join(sf.root, "data", "v.json.lock")
	if err := os.Mkdir(vaultLock, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	_, err := sf.keyring.switchLocked(ctx, sf.target, acc.b)
	if err == nil {
		t.Fatal("the switch reported success although the outgoing login could not be stored")
	}
	requireUnchanged(t, "after a failed archive", snap)
}

// R4.5: a symlinked target is refused before anything is written, the vault
// included. The second file is the hostile one: refusing only a symlinked
// .credentials.json, or checking after the archive, both fail here.
func TestSwitchLockedRefusesASymlinkedTargetAndWritesNothing(t *testing.T) {
	for _, which := range []string{"credentials", "global config"} {
		t.Run(which, func(t *testing.T) {
			sf, acc := switchPair(t)
			sf.writeHost(t, hostCreds(fullOAuth("x", testNow.Add(3*time.Hour))), hostGlobal(identityOf("acct-x", "x@example.invalid")))
			path := sf.credsPath()
			if which == "global config" {
				path = sf.globalPath()
			}
			elsewhere := filepath.Join(sf.root, "elsewhere.json")
			if err := os.Rename(path, elsewhere); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, path); err != nil {
				t.Fatal(err)
			}
			snap := snapshotFiles(t, sf.credsPath(), sf.globalPath(), elsewhere)
			accountsBefore := len(sf.state(t).Accounts)

			if _, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b); err == nil {
				t.Fatalf("a symlinked %s was accepted (I-7)", which)
			}
			requireUnchanged(t, "after refusing a symlink", snap)
			if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("the symlink at %s was replaced", path)
			}
			st := sf.state(t)
			if len(st.Accounts) != accountsBefore || accountByUUID(st, "acct-x") != nil {
				t.Error("the vault was written although the switch was refused")
			}
		})
	}
}

// R4.6: an unparseable live file is refused and left byte-identical; the other
// file and the vault are untouched too.
func TestSwitchLockedRefusesAnUnparseableFile(t *testing.T) {
	truncated := []byte(`{"claudeAiOauth": {"accessToken": "sk-ant-oat01-trunc`)
	for _, which := range []string{"credentials", "global config"} {
		t.Run(which, func(t *testing.T) {
			sf, acc := switchPair(t)
			sf.writeHost(t, hostCreds(fullOAuth("x", testNow.Add(3*time.Hour))), hostGlobal(identityOf("acct-x", "x@example.invalid")))
			path := sf.credsPath()
			if which == "global config" {
				path = sf.globalPath()
			}
			if err := os.WriteFile(path, truncated, 0o600); err != nil {
				t.Fatal(err)
			}
			snap := snapshotFiles(t, sf.credsPath(), sf.globalPath())

			_, err := sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
			if err == nil {
				t.Fatalf("an unparseable %s was accepted", which)
			}
			noTokenIn(t, "the parse error", err.Error())
			requireUnchanged(t, "after refusing an unparseable file", snap)
			if accountByUUID(sf.state(t), "acct-x") != nil {
				t.Error("the vault was written although the switch was refused")
			}
		})
	}
}

// R4.7, Q12: a stop between the two renames leaves both files parseable, with
// the incoming badge already in .credentials.json.
func TestSwitchLockedStopBetweenTheRenamesLeavesAParseablePair(t *testing.T) {
	sf, acc := switchPair(t)
	type stopHere struct{}
	hookRan := false
	sf.keyring.betweenRenames = func() {
		hookRan = true
		panic(stopHere{})
	}

	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stopHere); !ok {
					panic(r)
				}
			}
		}()
		_, _ = sf.keyring.switchLocked(context.Background(), sf.target, acc.b)
	}()

	if !hookRan {
		t.Fatal("the switch never reached the point between the two renames")
	}
	if got := liveTokens(t, sf.credsPath()); got.AccessToken != token("sk-ant-oat01-", "b") || got.RefreshToken != "" {
		t.Error(".credentials.json does not hold the incoming badge after a stop between the renames")
	}
	global := readDoc(t, sf.globalPath())
	if _, ok := global[credential.IdentityKey]; !ok {
		t.Error("the global config lost its oauthAccount after a stop between the renames")
	}
	var probe map[string]json.RawMessage
	raw, _ := os.ReadFile(sf.globalPath())
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Errorf("the global config is not parseable after a stop between the renames: %v", err)
	}
}

package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

func teamBadge() json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"accessToken": token("sk-ant-oat01-", "z"), "expiresAt": testNow.Add(time.Hour).UnixMilli()})

	return raw
}

func targetOf(t *testing.T, dir string) platform.ClaudeTarget {
	t.Helper()
	target, err := platform.ResolveTarget(dir, func(string) string { return "" }, "")
	if err != nil {
		t.Fatal(err)
	}

	return target
}

// What the first real member needed: the folder's own login is kept -- in the
// member's own vault, where kyomei renews it -- and only then does the team's
// badge take the folder.
func TestImportOwnKeepsTheLoginBeforeTheBadgeTakesTheFolder(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "own", 8*time.Hour)
	before, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	if !bytes.Contains(before, []byte("refreshToken")) {
		t.Fatal("the fixture's folder holds no login of its own")
	}

	adopted, err := f.keyring.ImportOwnThenWriteMemberBadge(context.Background(), targetOf(t, dir), teamBadge(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if adopted == nil {
		t.Fatal("no account was adopted")
	}
	state, _ := f.keyring.Store.Read()
	kept, err := state.Resolve(strconv.Itoa(*adopted))
	if err != nil || !kept.HasRefreshToken() {
		t.Fatalf("vault account %d after the import = %+v, %v; want the folder's login with its refresh token", *adopted, kept, err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	if bytes.Contains(after, []byte("refreshToken")) || !bytes.Contains(after, []byte(token("sk-ant-oat01-", "z"))) {
		t.Errorf("the folder after the import does not hold the team's badge: %s", after)
	}
	// The member's own redelivery must not write the folder back.
	for _, d := range state.Deliveries {
		if d.ConfigDir == dir {
			t.Errorf("the folder was recorded as a delivery of account %d: the member's timer would overwrite the team's badge", d.Account)
		}
	}
	// A second run finds a badge and has nothing to import.
	if again, err := f.keyring.ImportOwnThenWriteMemberBadge(context.Background(), targetOf(t, dir), teamBadge(), nil); err != nil || again != nil {
		t.Errorf("a second run = %v, %v; want nothing adopted", again, err)
	}
}

// A running Claude Code on the folder holds the same refresh token in memory.
// Taking it into the vault would leave a single-use token in two places.
func TestImportOwnRefusesAFolderWithARunningSession(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "own", 8*time.Hour)
	before, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	f.keyring.Sessions = func() []platform.ClaudeSession { return []platform.ClaudeSession{{PID: 4242, ConfigDir: dir}} }

	_, err := f.keyring.ImportOwnThenWriteMemberBadge(context.Background(), targetOf(t, dir), teamBadge(), nil)
	if !errors.Is(err, ErrHostLoginInUse) {
		t.Fatalf("err = %v, want ErrHostLoginInUse", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".credentials.json")); !bytes.Equal(before, after) {
		t.Error("the folder was written with a session running on it")
	}
	if state, _ := f.keyring.Store.Read(); len(state.Accounts) != 0 {
		t.Error("the login was taken into the vault with a session still holding it")
	}
}

// Nothing is overwritten unless the import succeeded first.
func TestImportOwnLeavesTheFolderAloneWhenTheVaultCannotKeepTheLogin(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "own", 8*time.Hour)
	before, _ := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	// A vault file that is not a vault: every read and update fails.
	vaultFile := filepath.Join(f.root, "data", "v.json")
	if err := os.MkdirAll(filepath.Dir(vaultFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vaultFile, []byte("not a vault"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := f.keyring.ImportOwnThenWriteMemberBadge(context.Background(), targetOf(t, dir), teamBadge(), nil); err == nil {
		t.Fatal("the badge was written although the login could not be kept")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, ".credentials.json")); !bytes.Equal(before, after) {
		t.Error("the folder's own login was overwritten without having been kept")
	}
}

// Without the flag nothing changed: the plain write still refuses.
func TestThePlainMemberWriteStillRefusesAnOwnLogin(t *testing.T) {
	f := newFixture(t)
	dir := f.login(t, "own", 8*time.Hour)
	if err := f.keyring.WriteMemberBadge(context.Background(), targetOf(t, dir), teamBadge(), nil); !errors.Is(err, ErrNotDelivered) {
		t.Errorf("err = %v, want ErrNotDelivered", err)
	}
}

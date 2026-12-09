package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The whole team flow through the CLI: a coordinator vault served over
// httptest, a member that joins, the operator approving its code, and a pull
// that writes a badge -- never a refresh token -- into the member's directory.
func TestJoinApprovePullThroughTheCLI(t *testing.T) {
	root := t.TempDir()
	store := useVault(t, filepath.Join(root, "coordinator"))
	t.Setenv("KYOMEI_MEMBER", filepath.Join(root, "member", "member.json"))
	t.Setenv("KYOMEI_NO_NOTIFY", "1")
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Alias: "work", Email: "a@example.invalid", OAuth: cliOAuth("a"), Identity: cliIdentity("a", "a@example.invalid")})

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	server := &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: store, Renewal: &refresh.Renewal{Store: store, Renewer: refuseRenewal{}, Now: time.Now}},
		Now:     time.Now,
		Log:     slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
	if _, err := server.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

	// Member: join prints the pairing code.
	code, stdout, stderr := runCLI("join", ts.URL, "--name", "ana")
	if code != exitActed {
		t.Fatalf("join exit %d: %s", code, stderr)
	}
	pairing := strings.TrimSpace(stdout)
	if info, _ := os.Stat(os.Getenv("KYOMEI_MEMBER")); info.Mode().Perm() != 0o600 {
		t.Errorf("member file mode %o, want 0600", info.Mode().Perm())
	}
	if code, _, _ := runCLI("join", ts.URL, "--name", "ana"); code != exitError {
		t.Errorf("a second join without --force exit %d, want 1", code)
	}

	jail := filepath.Join(root, "member", "claude")
	if code, _, _ := runCLI("pull", "--config-dir", jail); code != exitBlocked {
		t.Errorf("pull before approval exit %d, want 3 (pending)", code)
	}

	// Operator: the code is listed as pending, then approved.
	if code, stdout, _ := runCLI("team", "pending"); code != exitActed || !strings.Contains(stdout, pairing) {
		t.Errorf("team pending exit %d: %q", code, stdout)
	}
	if code, _, stderr := runCLI("team", "approve", pairing, "--accounts", "work"); code != exitActed {
		t.Fatalf("approve exit %d: %s", code, stderr)
	}

	// Member: the pull writes a badge.
	code, stdout, stderr = runCLI("pull", "--config-dir", jail, "--json")
	if code != exitActed {
		t.Fatalf("pull exit %d: %s", code, stderr)
	}
	var view pullView
	if err := json.Unmarshal([]byte(stdout), &view); err != nil || view.Account != 1 || view.Epoch != 1 {
		t.Fatalf("pull view = %s (%v)", stdout, err)
	}
	creds, err := os.ReadFile(filepath.Join(jail, ".credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(creds, []byte("sk-ant-oat01-")) || bytes.Contains(creds, []byte("refreshToken")) {
		t.Errorf("the member's credentials are not a badge: %s", creds)
	}
	if member, _ := os.ReadFile(os.Getenv("KYOMEI_MEMBER")); bytes.Contains(member, []byte("sk-ant-")) {
		t.Error("the member file holds a token")
	}

	// Operator: revoke; the member is refused from then on.
	if code, _, stderr := runCLI("team", "revoke", "ana", "--keep-badges"); code != exitActed {
		t.Fatalf("revoke exit %d: %s", code, stderr)
	}
	if code, _, _ := runCLI("pull", "--config-dir", jail); code != exitBlocked {
		t.Errorf("pull after revocation exit %d, want 3", code)
	}
}

// Fencing: a coordinator answering with an epoch older than one the member has
// seen is refused.
func TestPullRefusesAnOlderEpoch(t *testing.T) {
	root := t.TempDir()
	store := useVault(t, filepath.Join(root, "coordinator"))
	memberFile := filepath.Join(root, "member", "member.json")
	t.Setenv("KYOMEI_MEMBER", memberFile)
	_ = store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Email: "a@example.invalid", OAuth: cliOAuth("a")})

		return nil
	})
	server := &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: store, Renewal: &refresh.Renewal{Store: store, Renewer: refuseRenewal{}, Now: time.Now}},
		Now:     time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
	_, _ = server.TakeRole(context.Background())
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	_, stdout, _ := runCLI("join", ts.URL, "--name", "ana")
	runCLI("team", "approve", strings.TrimSpace(stdout), "--accounts", "1")

	raw, _ := os.ReadFile(memberFile)
	var state memberState
	_ = json.Unmarshal(raw, &state)
	state.HighestEpoch = 7
	raw, _ = json.Marshal(state)
	_ = os.WriteFile(memberFile, raw, 0o600)

	if code, _, stderr := runCLI("pull", "--config-dir", filepath.Join(root, "jail")); code != exitBlocked || !strings.Contains(stderr, "older epoch") {
		t.Errorf("pull from an older epoch exit %d: %s", code, stderr)
	}
}

// refuseRenewal fails every renewal: these tests run on fresh tokens, and a
// call to the real endpoint would be a bug.
type refuseRenewal struct{}

func (refuseRenewal) Renew(context.Context, string) (refresh.Grant, error) {
	return refresh.Grant{}, refresh.ErrInvalidGrant
}

// Found by the 2026-12-02 smoke test: after `team assign` moved a member to
// another account, `pull --watch` kept asking for the old one and failed in a
// loop. The saved account is a preference; an explicit --account is an order.
func TestPickBadgeFollowsAReassignment(t *testing.T) {
	two := []mesh.BadgePayload{{Account: 2}}
	if b, err := pickBadge(two, nil, "", 1); err != nil || b.Account != 2 {
		t.Errorf("saved 1, assigned 2: picked %d, %v", b.Account, err)
	}
	if _, err := pickBadge(two, nil, "1", 1); err == nil {
		t.Error("an explicit --account 1 silently got account 2")
	}
	both := []mesh.BadgePayload{{Account: 1}, {Account: 2}}
	if b, err := pickBadge(both, nil, "", 2); err != nil || b.Account != 2 {
		t.Errorf("saved 2 among 1 and 2: picked %d, %v", b.Account, err)
	}
	if _, err := pickBadge(both, nil, "", 0); err == nil {
		t.Error("two accounts and no choice did not ask for --account")
	}
}

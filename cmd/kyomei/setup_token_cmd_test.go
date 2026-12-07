package main

// `kyomei add --setup-token` and what the CLI says about a long-lived account (ROADMAP 3.13;
// operator, 2026-12-07). Hostile halves first: the token never comes from an argument, a
// refused token stores nothing, `renew` refuses rather than pretending, and the expiry warning
// fires once a day inside its window and not outside it.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

type setupTokenRig struct {
	h        *cliHost
	now      time.Time
	notifier *FakeNotifier
}

func newSetupTokenRig(t *testing.T) *setupTokenRig {
	t.Helper()
	h := newCLIHost(t, false)

	return &setupTokenRig{h: h, now: time.Now().Truncate(time.Second), notifier: &FakeNotifier{}}
}

func (r *setupTokenRig) run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), args, &stdout, &stderr, deps{notifier: r.notifier, now: func() time.Time { return r.now }})

	return code, stdout.String(), stderr.String()
}

func (r *setupTokenRig) tokenFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(r.h.root, "token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func (r *setupTokenRig) accounts(t *testing.T) []vault.Account {
	t.Helper()
	state, err := r.h.store.Read()
	if err != nil {
		t.Fatal(err)
	}

	return state.Accounts
}

func TestAddSetupTokenFromAFileStoresItAndSaysWhatItCosts(t *testing.T) {
	r := newSetupTokenRig(t)
	tok := cliToken("sk-ant-oat01-", "L")

	code, stdout, stderr := r.run("add", "--setup-token", "--token-file", r.tokenFile(t, tok+"\n"), "--alias", "ci")
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "1" {
		t.Errorf("stdout = %q, want the slot number", stdout)
	}
	for _, cost := range []string{"cannot be renewed", "usage", "claude.ai/settings/claude-code"} {
		if !strings.Contains(stderr, cost) {
			t.Errorf("stderr does not say %q:\n%s", cost, stderr)
		}
	}
	if strings.Contains(stdout+stderr, tok) {
		t.Error("the token was printed")
	}
	if got := r.accounts(t); len(got) != 1 || !got[0].LongLived || got[0].Alias != "ci" {
		t.Errorf("vault = %+v", got)
	}
}

func TestAddSetupTokenRefusesATokenOnTheCommandLineOrAMalformedOne(t *testing.T) {
	r := newSetupTokenRig(t)
	tok := cliToken("sk-ant-oat01-", "L")

	if code, _, _ := r.run("add", "--setup-token", tok); code != exitError {
		t.Errorf("token as an argument: exit %d, want %d (ps and the shell history keep arguments)", code, exitError)
	}
	if code, _, stderr := r.run("add", "--setup-token", "--token-file", r.tokenFile(t, cliToken("sk-ant-ort01-", "r"))); code != exitError || !strings.Contains(stderr, "not a setup token") {
		t.Errorf("a refresh token: exit %d, %q", code, stderr)
	}
	if got := r.accounts(t); len(got) != 0 {
		t.Errorf("%d accounts stored after two refusals", len(got))
	}
}

func TestListMarksALongLivedAccount(t *testing.T) {
	r := newSetupTokenRig(t)
	if code, _, stderr := r.run("add", "--setup-token", "--token-file", r.tokenFile(t, cliToken("sk-ant-oat01-", "L"))); code != exitActed {
		t.Fatalf("add: %s", stderr)
	}
	code, stdout, stderr := r.run("list", "--json")
	if code != exitActed {
		t.Fatalf("list: %s", stderr)
	}
	var view struct {
		Accounts []struct {
			LongLived  bool       `json:"longLived"`
			AccessOnly bool       `json:"accessOnly"`
			ExpiresAt  *time.Time `json:"expiresAt"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Accounts) != 1 || !view.Accounts[0].LongLived || !view.Accounts[0].AccessOnly || view.Accounts[0].ExpiresAt == nil {
		t.Fatalf("list = %s", stdout)
	}
	if left := view.Accounts[0].ExpiresAt.Sub(r.now); left < coordinator.SetupTokenLife-time.Minute {
		t.Errorf("expires in %s, want about a year", left)
	}
}

func TestRenewRefusesALongLivedAccount(t *testing.T) {
	r := newSetupTokenRig(t)
	if code, _, stderr := r.run("add", "--setup-token", "--token-file", r.tokenFile(t, cliToken("sk-ant-oat01-", "L"))); code != exitActed {
		t.Fatalf("add: %s", stderr)
	}
	code, stdout, stderr := r.run("renew", "1")
	if code != exitError || !strings.Contains(stderr, "cannot be renewed") || stdout != "" {
		t.Errorf("renew: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestTheTimerWarnsOnceADayInTheLastMonthOfASetupToken(t *testing.T) {
	r := newSetupTokenRig(t)
	if code, _, stderr := r.run("add", "--setup-token", "--token-file", r.tokenFile(t, cliToken("sk-ant-oat01-", "L")), "--alias", "ci"); code != exitActed {
		t.Fatalf("add: %s", stderr)
	}

	r.run("tick")
	if len(r.notifier.notices) != 0 {
		t.Fatalf("a year left, %d notices", len(r.notifier.notices))
	}

	r.now = r.now.Add(coordinator.SetupTokenLife - 20*24*time.Hour)
	r.run("tick")
	r.run("tick")
	if len(r.notifier.notices) != 1 {
		t.Fatalf("%d notices in one day of the last month, want 1", len(r.notifier.notices))
	}
	if n := r.notifier.notices[0]; n.Reason != platform.ReasonSetupTokenExpiring || n.Account != 1 || n.Alias != "ci" {
		t.Errorf("notice = %+v", n)
	}

	r.now = r.now.Add(25 * time.Hour)
	r.run("tick")
	if len(r.notifier.notices) != 2 {
		t.Errorf("%d notices after another day, want 2", len(r.notifier.notices))
	}
}

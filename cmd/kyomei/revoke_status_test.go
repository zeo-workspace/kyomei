package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/refresh"
)

// RotatingRenewer stands in for the provider's token endpoint: each renewal
// answers a new pair, which is what kills the badges handed out before it.
type RotatingRenewer struct{ calls atomic.Int32 }

func (r *RotatingRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	n := r.calls.Add(1)
	fill := string(rune('p' + n))

	return refresh.Grant{
		AccessToken: cliToken("sk-ant-oat01-", fill), RefreshToken: cliToken("sk-ant-ort01-", fill), ExpiresAt: time.Now().Add(8 * time.Hour),
	}, nil
}

func (r *memberRig) leader(renewer refresh.Renewer, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), args, &stdout, &stderr, deps{secrets: r.secrets, renewer: renewer})

	return code, stdout.String(), stderr.String()
}

// A removed person keeping hours of access is the surprising default: a
// revocation ends the badges the member holds unless asked not to.
func TestRevokingAMemberEndsItsBadgesByDefault(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	renewer := &RotatingRenewer{}
	code, _, stderr := r.leader(renewer, "team", "revoke", "ana")
	if code != exitActed {
		t.Fatalf("revoke exit %d: %s", code, stderr)
	}
	if renewer.calls.Load() != 1 {
		t.Errorf("revoke renewed %d account(s), want the member's one", renewer.calls.Load())
	}
	state, _ := r.store.Read()
	if bytes.Contains(state.Accounts[0].OAuth, []byte(cliToken("sk-ant-oat01-", "a"))) {
		t.Error("the access token the member held is still the account's current one")
	}
	if !strings.Contains(stderr, "dead") {
		t.Errorf("revoke does not say the badges are dead: %s", stderr)
	}
}

func TestRevokeKeepBadgesRenewsNothing(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	renewer := &RotatingRenewer{}
	code, _, stderr := r.leader(renewer, "team", "revoke", "ana", "--keep-badges")
	if code != exitActed || renewer.calls.Load() != 0 {
		t.Fatalf("revoke --keep-badges exit %d with %d renewal(s): %s", code, renewer.calls.Load(), stderr)
	}
	if !strings.Contains(stderr, "until it expires") {
		t.Errorf("revoke --keep-badges does not say the badge lives on: %s", stderr)
	}
}

// 0.7.0's flag keeps working, now that it names the default.
func TestRevokeStillAcceptsRotate(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	renewer := &RotatingRenewer{}
	if code, _, stderr := r.leader(renewer, "team", "revoke", "ana", "--rotate"); code != exitActed || renewer.calls.Load() != 1 {
		t.Errorf("revoke --rotate exit %d with %d renewal(s): %s", code, renewer.calls.Load(), stderr)
	}
}

// The member is gone even when a renewal fails; what is left alive is said,
// and the exit code is not a clean one.
func TestRevokeSaysWhichBadgesItCouldNotEnd(t *testing.T) {
	r := newMemberRig(t)
	r.joinApproved(t)
	code, _, stderr := r.leader(refuseRenewal{}, "team", "revoke", "ana")
	if code != exitError || !strings.Contains(stderr, "until it expires") {
		t.Errorf("revoke with a failing renewal exit %d: %s", code, stderr)
	}
	if state, _ := r.store.Read(); len(state.Members) != 0 {
		t.Error("the member survived a revocation whose rotation failed")
	}
}

// The question a member asks when the leader's desktop is asleep.
func TestStatusAnswersWhatAMemberAsksWhenTheCoordinatorIsQuiet(t *testing.T) {
	r := newMemberRig(t)
	if code, _, _ := r.cli(context.Background(), "status"); code != exitNothing {
		t.Errorf("status on a machine that joined nothing exit %d, want 2", code)
	}
	r.joinApproved(t)
	r.cli(context.Background(), "pull", "--config-dir", r.jail)
	// A watch is running: what is tested here is the report, and C7's exit
	// for a missing watch has its own test (status_watch_test.go).
	markWatchPass(t, time.Now())

	code, stdout, stderr := r.cli(context.Background(), "status", "--json")
	if code != exitActed {
		t.Fatalf("status exit %d: %s", code, stderr)
	}
	var view statusView
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("status --json = %s (%v)", stdout, err)
	}
	if view.Name != "ana" || view.URL != r.url || !view.Coordinator.Reachable || view.Coordinator.Epoch == 0 || view.Keys != "keyring" {
		t.Errorf("status = %+v", view)
	}
	if len(view.Folders) != 1 || view.Folders[0].ConfigDir != r.jail || view.Folders[0].Slot != "t1" ||
		view.Folders[0].State != "badge" || view.Folders[0].SecondsLeft < 3600 {
		t.Errorf("status folders = %+v", view.Folders)
	}
	if _, stdout, _ = r.cli(context.Background(), "status"); !strings.Contains(stdout, "reachable") || !strings.Contains(stdout, r.jail) || !strings.Contains(stdout, "t1") {
		t.Errorf("plain status = %q", stdout)
	}

	// The leader's machine is asleep: the member still learns how long its
	// folders have, which is what it needs to know.
	asleep := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer asleep.Close()
	raw, _ := os.ReadFile(r.memberFile)
	var state map[string]json.RawMessage
	_ = json.Unmarshal(raw, &state)
	state["url"], _ = json.Marshal(asleep.URL)
	raw, _ = json.Marshal(state)
	_ = os.WriteFile(r.memberFile, raw, 0o600)
	code, stdout, _ = r.cli(context.Background(), "status", "--json")
	_ = json.Unmarshal([]byte(stdout), &view)
	if code != exitActed || view.Coordinator.Reachable || view.Coordinator.Error == "" || len(view.Folders) != 1 || view.Folders[0].SecondsLeft < 3600 {
		t.Errorf("status with the coordinator down exit %d: %+v", code, view)
	}

	// A folder taken over by a login of its own is said, not hidden.
	own, _ := json.Marshal(map[string]json.RawMessage{"claudeAiOauth": cliOAuth("own")})
	_ = os.WriteFile(r.jail+"/.credentials.json", own, 0o600)
	_, stdout, _ = r.cli(context.Background(), "status", "--json")
	_ = json.Unmarshal([]byte(stdout), &view)
	if view.Folders[0].State != "own-login" {
		t.Errorf("a folder holding a login of its own is reported as %q", view.Folders[0].State)
	}
}

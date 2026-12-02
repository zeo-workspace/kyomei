package main

// An account that needs a login says so (2026-12-02): `deliver --json` prints
// a machine-readable needs-login error, `list --json` carries the renewal
// health, and the desktop is told once per day per account. The token
// endpoint is an httptest server and the desktop a FakeNotifier: nothing here
// reaches Anthropic or the operator's session.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// FakeNotifier stands in for the desktop: it records every notice.
type FakeNotifier struct {
	notices []platform.LoginNotice
	fail    error
}

func (f *FakeNotifier) NotifyNeedsLogin(_ context.Context, n platform.LoginNotice) (string, error) {
	f.notices = append(f.notices, n)

	return "fake", f.fail
}

// reloginRig is a sandboxed host with a third account, "jail", whose token
// expires in left, a fake token endpoint answering status and body, and a
// clock the test moves.
type reloginRig struct {
	h        *cliHost
	now      time.Time
	notifier *FakeNotifier
	renewer  *refresh.HTTPRenewer
	jailDir  string
}

func newReloginRig(t *testing.T, left time.Duration, status int, body string) *reloginRig {
	t.Helper()
	h := newCLIHost(t, false)
	h.seedTwo(t)
	r := &reloginRig{h: h, now: time.Now().Truncate(time.Second), notifier: &FakeNotifier{}, jailDir: filepath.Join(h.root, "jail")}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	r.renewer = &refresh.HTTPRenewer{Client: server.Client(), Endpoint: server.URL, Now: r.clock}

	block, _ := json.Marshal(map[string]any{
		"accessToken":  cliToken("sk-ant-oat01-", "j"),
		"refreshToken": cliToken("sk-ant-ort01-", "j"),
		"expiresAt":    r.now.Add(left).UnixMilli(),
	})
	if err := h.store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "acct-j", Alias: "jail", Email: "j@example.invalid", OAuth: block})

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return r
}

func (r *reloginRig) clock() time.Time { return r.now }

func (r *reloginRig) run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := runWith(context.Background(), args, &stdout, &stderr, deps{renewer: r.renewer, notifier: r.notifier, now: r.clock})

	return code, stdout.String(), stderr.String()
}

func (r *reloginRig) account(t *testing.T) vault.Account {
	t.Helper()
	state, err := r.h.store.Read()
	if err != nil {
		t.Fatal(err)
	}
	a, err := state.Resolve("jail")
	if err != nil {
		t.Fatal(err)
	}

	return *a
}

func noSecretIn(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, "sk-ant-") || strings.Contains(text, "@example.invalid") || strings.Contains(text, "acct-") {
		t.Errorf("%s carries a token, an e-mail or an account id: %s", what, text)
	}
}

func TestDeliverJSONSaysNeedsLoginAndTheDesktopIsToldOncePerDay(t *testing.T) {
	r := newReloginRig(t, 10*time.Minute, http.StatusBadRequest, `{"error":"invalid_grant"}`)

	for attempt := 1; attempt <= 2; attempt++ {
		code, stdout, stderr := r.run("deliver", "jail", "--config-dir", r.jailDir, "--json")
		if code != exitBlocked {
			t.Fatalf("attempt %d: exit %d, want %d; stderr: %s", attempt, code, exitBlocked, stderr)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("attempt %d: stdout is not JSON: %q", attempt, stdout)
		}
		want := map[string]any{"schemaVersion": float64(1), "error": map[string]any{"code": "needs-login", "account": float64(3)}}
		if gotJSON, _ := json.Marshal(got); string(gotJSON) != mustJSON(t, want) {
			t.Errorf("attempt %d: stdout = %s, want %s", attempt, gotJSON, mustJSON(t, want))
		}
		noSecretIn(t, "stdout", stdout)
		noSecretIn(t, "stderr", stderr)
	}
	if len(r.notifier.notices) != 1 {
		t.Fatalf("notices = %d, want 1 within a day", len(r.notifier.notices))
	}
	if n := r.notifier.notices[0]; n.Account != 3 || n.Alias != "jail" || n.Reason != platform.ReasonRefused {
		t.Errorf("notice = %+v", n)
	}
	if at := r.account(t).NotifiedAt; at == nil || !at.Equal(r.now) {
		t.Errorf("notifiedAt = %v, want %v", at, r.now)
	}

	r.now = r.now.Add(25 * time.Hour)
	if code, _, _ := r.run("deliver", "jail", "--config-dir", r.jailDir); code != exitBlocked {
		t.Fatalf("exit %d after a day", code)
	}
	if len(r.notifier.notices) != 2 {
		t.Errorf("notices = %d after a day, want a reminder", len(r.notifier.notices))
	}
}

func TestATransientFailureNotifiesOnlyUnderHalfAnHour(t *testing.T) {
	r := newReloginRig(t, 45*time.Minute, http.StatusServiceUnavailable, `{"error":"overloaded"}`)
	code, stdout, stderr := r.run("deliver", "jail", "--config-dir", r.jailDir, "--json")
	if code != exitError || stdout != "" {
		t.Fatalf("exit %d, stdout %q; stderr %s", code, stdout, stderr)
	}
	if len(r.notifier.notices) != 0 {
		t.Fatalf("notified with 45 minutes left: %+v", r.notifier.notices)
	}

	r.now = r.now.Add(25 * time.Minute)
	if code, _, _ := r.run("renew", "jail"); code != exitError {
		t.Fatalf("renew exit %d, want %d", code, exitError)
	}
	if len(r.notifier.notices) != 1 || r.notifier.notices[0].Reason != platform.ReasonRenewalFailing {
		t.Fatalf("notices = %+v, want one renewal-failing", r.notifier.notices)
	}
	a := r.account(t)
	if a.Quarantined || a.LastRenewError != "overloaded" || a.ConsecutiveFailures != 2 {
		t.Errorf("account = quarantined %v, code %q, failures %d", a.Quarantined, a.LastRenewError, a.ConsecutiveFailures)
	}
}

func TestListJSONCarriesTheRenewalHealth(t *testing.T) {
	r := newReloginRig(t, 10*time.Minute, http.StatusBadRequest, `{"error":"invalid_grant"}`)
	if code, _, _ := r.run("deliver", "jail", "--config-dir", r.jailDir); code != exitBlocked {
		t.Fatalf("exit %d", code)
	}
	code, stdout, _ := r.run("list", "--json")
	if code != exitActed {
		t.Fatalf("list exit %d", code)
	}
	var view struct {
		SchemaVersion int `json:"schemaVersion"`
		Accounts      []struct {
			Number              int        `json:"number"`
			NeedsLogin          bool       `json:"needsLogin"`
			QuarantinedAt       *time.Time `json:"quarantinedAt"`
			LastRenewError      string     `json:"lastRenewError"`
			ConsecutiveFailures int        `json:"consecutiveFailures"`
			NotifiedAt          *time.Time `json:"notifiedAt"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatal(err)
	}
	if view.SchemaVersion != 1 || len(view.Accounts) != 3 {
		t.Fatalf("view = %+v", view)
	}
	for _, a := range view.Accounts[:2] {
		if a.NeedsLogin || a.ConsecutiveFailures != 0 {
			t.Errorf("healthy account %d reads %+v", a.Number, a)
		}
	}
	j := view.Accounts[2]
	if !j.NeedsLogin || j.QuarantinedAt == nil || j.LastRenewError != "invalid_grant" || j.ConsecutiveFailures != 1 || j.NotifiedAt == nil {
		t.Errorf("quarantined account reads %+v", j)
	}
	if strings.Contains(stdout, "sk-ant-") {
		t.Error("list --json printed a token")
	}
}

func TestAFailedNoticeIsRetriedNextTimeAndLoggedAsJSON(t *testing.T) {
	r := newReloginRig(t, 10*time.Minute, http.StatusBadRequest, `{"error":"invalid_grant"}`)
	r.notifier.fail = errors.New("no desktop")
	_, _, stderr := r.run("deliver", "jail", "--config-dir", r.jailDir)
	if r.account(t).NotifiedAt != nil {
		t.Error("a notice nobody received still blocks the next one for a day")
	}
	if !strings.Contains(stderr, `"level":"WARN"`) || !strings.Contains(stderr, `"account":3`) {
		t.Errorf("no structured warning for the failed notice: %s", stderr)
	}
	r.notifier.fail = nil
	r.run("deliver", "jail", "--config-dir", r.jailDir)
	if len(r.notifier.notices) != 2 || r.account(t).NotifiedAt == nil {
		t.Errorf("notices = %d after a retry", len(r.notifier.notices))
	}
}

func TestKyomeiNoNotifySilencesTheDesktop(t *testing.T) {
	env := map[string]string{"KYOMEI_NO_NOTIFY": "1", "XDG_RUNTIME_DIR": "/run/user/1000"}
	if _, ok := notifierFromEnv(func(k string) string { return env[k] }).(silentNotifier); !ok {
		t.Error("KYOMEI_NO_NOTIFY=1 still notifies")
	}
	if _, ok := notifierFromEnv(func(string) string { return "" }).(*platform.DesktopNotifier); !ok {
		t.Error("without KYOMEI_NO_NOTIFY the desktop notifier is not used")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

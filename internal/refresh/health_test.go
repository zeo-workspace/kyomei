package refresh

// Renewal health (2026-12-02): every renewal attempt leaves its outcome on the
// account -- when it last succeeded, the last failure's code, how many failed
// in a row, when it was quarantined -- so `list --json` can say an account
// needs a login without anyone reading a log. The fake token endpoint is an
// httptest server: no test reaches the real one.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// fakeEndpoint answers every renewal with status and body.
func fakeEndpoint(t *testing.T, status int, body string) *HTTPRenewer {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	return &HTTPRenewer{Client: server.Client(), Endpoint: server.URL, Now: func() time.Time { return testNow }}
}

func onlyAccount(t *testing.T, store *vault.Store) vault.Account {
	t.Helper()
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Accounts) != 1 {
		t.Fatalf("%d accounts", len(state.Accounts))
	}

	return state.Accounts[0]
}

func TestASuccessfulRenewalRecordsWhenAndClearsTheFailures(t *testing.T) {
	store := seeded(t, testNow.Add(10*time.Minute))
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Accounts[0].LastRenewError = "http_503"
		st.Accounts[0].ConsecutiveFailures = 4

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := &Renewal{Store: store, Renewer: &RotatingRenewer{}, Now: func() time.Time { return testNow }}
	if _, err := r.EnsureFresh(context.Background(), "1", time.Hour); err != nil {
		t.Fatal(err)
	}
	got := onlyAccount(t, store)
	if got.LastRenewedAt == nil || !got.LastRenewedAt.Equal(testNow) {
		t.Errorf("lastRenewedAt = %v, want %v", got.LastRenewedAt, testNow)
	}
	if got.LastRenewError != "" || got.ConsecutiveFailures != 0 {
		t.Errorf("failures not cleared: %q, %d", got.LastRenewError, got.ConsecutiveFailures)
	}
}

func TestATransientFailureIsRecordedAndLeavesTheTokensAlone(t *testing.T) {
	store := seeded(t, testNow.Add(10*time.Minute))
	before := onlyAccount(t, store)
	var log bytes.Buffer
	r := &Renewal{
		Store:   store,
		Renewer: fakeEndpoint(t, http.StatusServiceUnavailable, `{"error":"overloaded","detail":"sk-ant-ort01-from-the-body"}`),
		Events:  observability.NewEmitter(&log, slog.LevelDebug),
		Now:     func() time.Time { return testNow },
	}

	for attempt := 1; attempt <= 2; attempt++ {
		_, err := r.EnsureFresh(context.Background(), "1", time.Hour)
		var failed *FailedRenewal
		if !errors.As(err, &failed) {
			t.Fatalf("attempt %d: err = %v, want a *FailedRenewal", attempt, err)
		}
		if errors.Is(err, ErrQuarantined) {
			t.Fatalf("attempt %d: a 503 quarantined the account", attempt)
		}
		if failed.Account != 1 || failed.Code != "overloaded" {
			t.Errorf("attempt %d: failure = account %d code %q", attempt, failed.Account, failed.Code)
		}
		got := onlyAccount(t, store)
		if got.ConsecutiveFailures != attempt || got.LastRenewError != "overloaded" || got.Quarantined {
			t.Errorf("attempt %d: recorded %d failures, code %q, quarantined %v", attempt, got.ConsecutiveFailures, got.LastRenewError, got.Quarantined)
		}
		if !bytes.Equal(got.OAuth, before.OAuth) {
			t.Errorf("attempt %d: a failed renewal changed the tokens", attempt)
		}
	}

	if !strings.Contains(log.String(), `"event":"renew-failed"`) || !strings.Contains(log.String(), `"level":"WARN"`) {
		t.Errorf("no renew-failed WARN event: %s", log.String())
	}
	if strings.Contains(log.String(), "sk-ant-") {
		t.Error("the log carries a token or the response body")
	}
}

func TestAQuarantineRecordsWhenAndResetsTheNotification(t *testing.T) {
	store := seeded(t, testNow.Add(-time.Minute))
	earlier := testNow.Add(-48 * time.Hour)
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Accounts[0].NotifiedAt = &earlier

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := &Renewal{Store: store, Renewer: fakeEndpoint(t, http.StatusBadRequest, `{"error":"invalid_grant"}`), Now: func() time.Time { return testNow }}

	_, err := r.EnsureFresh(context.Background(), "1", time.Hour)
	var failed *FailedRenewal
	if !errors.As(err, &failed) || !errors.Is(err, ErrQuarantined) || failed.Account != 1 || failed.Code != "invalid_grant" {
		t.Fatalf("err = %v (%+v), want a quarantine of account 1 coded invalid_grant", err, failed)
	}
	got := onlyAccount(t, store)
	if !got.Quarantined || got.QuarantinedAt == nil || !got.QuarantinedAt.Equal(testNow) {
		t.Errorf("quarantine not recorded with its time: %v, %v", got.Quarantined, got.QuarantinedAt)
	}
	if got.LastRenewError != "invalid_grant" || got.ConsecutiveFailures != 1 {
		t.Errorf("recorded code %q, %d failures", got.LastRenewError, got.ConsecutiveFailures)
	}
	if got.NotifiedAt != nil {
		t.Error("a new quarantine kept the notification of an earlier problem: nobody would be told")
	}

	// The fast refusal of an account already quarantined names it too.
	_, err = r.EnsureFresh(context.Background(), "1", time.Hour)
	if !errors.As(err, &failed) || failed.Account != 1 || !errors.Is(err, ErrQuarantined) {
		t.Errorf("fast refusal = %v", err)
	}
	if onlyAccount(t, store).ConsecutiveFailures != 1 {
		t.Error("a refusal that never called upstream was counted as a failure")
	}
}

// Until the refresh token is used, whoever asked can still stop.
func TestARenewalCancelledBeforeItBeganUsesNoToken(t *testing.T) {
	store := seeded(t, testNow.Add(-time.Minute))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	renewer := &RotatingRenewer{}
	r := &Renewal{Store: store, Renewer: renewer, Now: func() time.Time { return testNow }}
	if _, err := r.EnsureFresh(ctx, "1", time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled renewal: %v, want context.Canceled", err)
	}
	if got := onlyAccount(t, store); renewer.calls.Load() != 0 || got.ConsecutiveFailures != 0 || got.LastRenewError != "" {
		t.Errorf("%d calls, recorded %d, %q; want nothing done and nothing recorded", renewer.calls.Load(), got.ConsecutiveFailures, got.LastRenewError)
	}
}

// HeldRenewer answers when it is let go, unless its caller gave up before.
type HeldRenewer struct {
	asked, letGo chan struct{}
}

func (h HeldRenewer) Renew(ctx context.Context, _ string) (Grant, error) {
	close(h.asked)
	select {
	case <-ctx.Done():
		return Grant{}, ctx.Err()
	case <-h.letGo:
		return Grant{AccessToken: token("sk-ant-oat01-", "9"), RefreshToken: token("sk-ant-ort01-", "9"), ExpiresAt: testNow.Add(8 * time.Hour)}, nil
	}
}

// The endpoint has the token already when the member hangs up or the service is
// told to stop: its answer is the only login left, and it is waited for.
func TestARenewalUnderWayIsFinishedWhoeverLeaves(t *testing.T) {
	store := seeded(t, testNow.Add(-time.Minute))
	held := HeldRenewer{asked: make(chan struct{}), letGo: make(chan struct{})}
	r := &Renewal{Store: store, Renewer: held, Now: func() time.Time { return testNow }}
	if !r.Settle(time.Second) {
		t.Fatal("nothing is under way, and it waited")
	}
	ctx, hangUp := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		_, err := r.EnsureFresh(ctx, "1", time.Hour)
		ended <- err
	}()
	<-held.asked
	hangUp()
	if r.Settle(20 * time.Millisecond) {
		t.Fatal("a renewal is under way, and it did not wait for it")
	}
	close(held.letGo)
	if !r.Settle(5 * time.Second) {
		t.Fatal("the renewal ended, and it went on waiting")
	}
	if err := <-ended; err != nil {
		t.Fatalf("the renewal: %v", err)
	}
	if got := onlyAccount(t, store); !strings.Contains(string(got.OAuth), token("sk-ant-ort01-", "9")) {
		t.Error("the new login was thrown away")
	}
}

func TestFailureCodesAreAFixedVocabularyNeverTheBody(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{400, `{"error":"invalid_grant"}`, "invalid_grant"},
		{429, `{"error":"rate_limit_error"}`, "rate_limit_error"},
		{500, `oops`, "http_500"},
		{502, `{"error":"sk-ant-ort01-AAAA"}`, "http_502"},
		{400, `{"error":"` + strings.Repeat("a", 65) + `"}`, "http_400"},
		{200, `{"access_token":"A"}`, "malformed_response"},
	} {
		_, err := fakeEndpoint(t, tc.status, tc.body).Renew(context.Background(), "t")
		if got := FailureCode(err); got != tc.want {
			t.Errorf("%d %s: code %q, want %q", tc.status, tc.body, got, tc.want)
		}
	}
	down := &HTTPRenewer{Client: http.DefaultClient, Endpoint: "http://127.0.0.1:1/", Now: time.Now}
	_, err := down.Renew(context.Background(), "t")
	if got := FailureCode(err); got != "unreachable" {
		t.Errorf("a refused connection is coded %q, want unreachable", got)
	}
	if got := FailureCode(errors.New("anything else")); got != "renew_failed" {
		t.Errorf("an unknown error is coded %q", got)
	}
}

func TestTheVaultReadsAnAccountWrittenBeforeTheHealthFields(t *testing.T) {
	var a vault.Account
	if err := json.Unmarshal([]byte(`{"number":1,"oauth":{},"quarantined":true}`), &a); err != nil {
		t.Fatal(err)
	}
	if !a.Quarantined || a.QuarantinedAt != nil || a.ConsecutiveFailures != 0 {
		t.Errorf("old slot read as %+v", a)
	}
}

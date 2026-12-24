package quota

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const testOrganization = "00000000-0000-4000-8000-0000000000aa"

var testReset = ResetRequest{OrganizationUUID: testOrganization, GrantID: "synthetic-weekly", RequestID: "11111111-1111-4111-8111-111111111111"}

// resetServer answers every request with status and body, and counts them.
func resetServer(t *testing.T, status int, body string) (*HTTPResetClient, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	client := NewHTTPResetClient()
	client.Origin = srv.URL

	return client, &hits
}

func TestResetsReadsTheUsageEndpointWithTheBlockAskedFor(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		_, _ = w.Write([]byte(sampleResets))
	}))
	defer srv.Close()
	client := NewHTTPResetClient()
	client.Origin = srv.URL

	s, err := client.Resets(context.Background(), "tok-123")
	if err != nil || len(s.Grants) != 2 {
		t.Fatalf("status = %+v, %v", s, err)
	}
	if got.Method != http.MethodGet || got.URL.RequestURI() != "/api/oauth/usage?cedar_ember=1&skip_spend=1" {
		t.Errorf("request = %s %s", got.Method, got.URL.RequestURI())
	}
	for header, want := range map[string]string{
		"Authorization": "Bearer tok-123", "anthropic-beta": oauthBeta, "Accept": "application/json", "User-Agent": "kyomei",
	} {
		if got.Header.Get(header) != want {
			t.Errorf("%s = %q, want %q", header, got.Header.Get(header), want)
		}
	}
}

func TestUseResetPostsTheThreeFieldsToTheOrganization(t *testing.T) {
	var got *http.Request
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"result": "reset", "resets_left": 1, "cleared": ["five_hour"], "cooldown_until": "2026-12-25T00:00:00Z"}`))
	}))
	defer srv.Close()
	client := NewHTTPResetClient()
	client.Origin = srv.URL

	answer, err := client.UseReset(context.Background(), "tok-123", testReset)
	if err != nil {
		t.Fatal(err)
	}
	if answer.Outcome != OutcomeReset || answer.Left == nil || *answer.Left != 1 || !slices.Equal(answer.Cleared, []string{"five_hour"}) || answer.CooldownUntil.IsZero() {
		t.Errorf("answer = %+v", answer)
	}
	if got.Method != http.MethodPost || got.URL.RequestURI() != "/api/organizations/"+testOrganization+"/reset_rate_limits" {
		t.Errorf("request = %s %s", got.Method, got.URL.RequestURI())
	}
	want := map[string]string{"program": "cedar_ember", "grant_id": testReset.GrantID, "request_id": testReset.RequestID}
	if !maps.Equal(body, want) {
		t.Errorf("body = %v, want %v", body, want)
	}
	for header, want := range map[string]string{
		"Authorization": "Bearer tok-123", "anthropic-beta": oauthBeta, "Content-Type": "application/json", "User-Agent": "kyomei",
	} {
		if got.Header.Get(header) != want {
			t.Errorf("%s = %q, want %q", header, got.Header.Get(header), want)
		}
	}
}

func TestUseResetReadsEachOutcome(t *testing.T) {
	for body, want := range map[string]ResetAnswer{
		`{"result": "reset"}`:                                     {Outcome: OutcomeReset},
		`{"result": "already_used"}`:                              {Outcome: OutcomeAlreadyUsed},
		`{"result": "not_limited"}`:                               {Outcome: OutcomeNotLimited},
		`{"result": "cooldown"}`:                                  {Outcome: OutcomeCooldown},
		`{"result": "ineligible", "reason": "tenure"}`:            {Outcome: OutcomeIneligible, Reason: "tenure"},
		`{"result": "unavailable", "reason": "not_next_grant"}`:   {Outcome: OutcomeUnavailable, Reason: "not_next_grant"},
		`{"result": "reset", "reason": "reset_unconfirmed"}`:      {Outcome: OutcomeUnknown, Reason: "reset_unconfirmed"},
		`{"result": "cooldown", "reason": "stamp_indeterminate"}`: {Outcome: OutcomeUnknown, Reason: "stamp_indeterminate"},
		`{"result": "teleported\u001b[2J"}`:                       {Outcome: OutcomeUnknown, Reason: "teleported[2J"},
		`{}`:                                                      {Outcome: OutcomeUnknown},
	} {
		client, _ := resetServer(t, http.StatusOK, body)
		got, err := client.UseReset(context.Background(), "tok", testReset)
		if err != nil || got.Outcome != want.Outcome || got.Reason != want.Reason {
			t.Errorf("%s = %+v, %v; want %+v", body, got, err, want)
		}
	}
}

// Whatever comes back, the request that spends a reset leaves once: not on a
// redirect, which would also carry the token elsewhere, and not on a failure.
func TestUseResetIsSentOnce(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		code   string
	}{
		"unauthorized": {http.StatusUnauthorized, ``, "http-401"},
		"rate limited": {http.StatusTooManyRequests, ``, "http-429"},
		"server error": {http.StatusBadGateway, ``, "http-502"},
		"not json":     {http.StatusOK, `<html>`, "bad-response"},
		"over the cap": {http.StatusOK, `{"result": "reset", "pad": "` + strings.Repeat("x", 256<<10) + `"}`, "bad-response"},
	} {
		client, hits := resetServer(t, c.status, c.body)
		_, err := client.UseReset(context.Background(), "tok", testReset)
		if FailureCode(err) != c.code || hits.Load() != 1 {
			t.Errorf("%s: code %q after %d request(s), want %q after 1", name, FailureCode(err), hits.Load(), c.code)
		}
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	client := NewHTTPResetClient()
	client.Origin = srv.URL
	if _, err := client.UseReset(context.Background(), "tok", testReset); FailureCode(err) != "http-307" || hits.Load() != 1 {
		t.Errorf("a redirect: %v after %d request(s)", err, hits.Load())
	}
}

func TestALostAnswerIsUnreachableAndNamesNoOrganization(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()
	client := NewHTTPResetClient()
	client.Origin = srv.URL

	_, err := client.UseReset(context.Background(), "tok-123", testReset)
	if !errors.Is(err, ErrUnreachable) || hits.Load() != 1 {
		t.Fatalf("err = %v after %d request(s), want ErrUnreachable after 1", err, hits.Load())
	}
	if strings.Contains(err.Error(), testOrganization) || strings.Contains(err.Error(), "tok-123") {
		t.Errorf("the error carries the organization or the token: %v", err)
	}
}

func TestUseResetRefusesAnIdItWouldNotSend(t *testing.T) {
	for name, change := range map[string]func(*ResetRequest){
		"organization": func(r *ResetRequest) { r.OrganizationUUID = "../../oauth" },
		"no org":       func(r *ResetRequest) { r.OrganizationUUID = "" },
		"grant":        func(r *ResetRequest) { r.GrantID = "Grant One" },
		"long grant":   func(r *ResetRequest) { r.GrantID = strings.Repeat("g", 41) },
		"request":      func(r *ResetRequest) { r.RequestID = "a b" },
	} {
		client, hits := resetServer(t, http.StatusOK, `{"result": "reset"}`)
		request := testReset
		change(&request)
		if _, err := client.UseReset(context.Background(), "tok", request); !errors.Is(err, ErrResetNotSent) || hits.Load() != 0 {
			t.Errorf("%s: %v after %d request(s), want ErrResetNotSent after none", name, err, hits.Load())
		}
	}
}

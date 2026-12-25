package quota

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var planNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// sampleProfile has the shape of the endpoint's answer, with the names and
// e-mails that must never leave it.
const sampleProfile = `{"account":{"uuid":"00000000-0000-4000-8000-0000000000aa","full_name":"Secret Person","email":"secret@example.invalid"},
"organization":{"uuid":"00000000-0000-4000-8000-0000000000bb","name":"Secret Org","subscription_status":%STATUS%}}`

func profileServer(t *testing.T, handler http.HandlerFunc) *HTTPPlanReader {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	reader := NewHTTPPlanReader()
	reader.Endpoint = srv.URL + "/api/oauth/profile"

	return reader
}

func TestPlanReaderAsksTheProfileAsTheUsageReaderAsks(t *testing.T) {
	var got *http.Request
	reader := profileServer(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		_, _ = w.Write([]byte(strings.Replace(sampleProfile, "%STATUS%", `"canceled"`, 1)))
	})
	status, err := reader.ReadPlan(context.Background(), "tok-123")
	if err != nil || status != "canceled" {
		t.Fatalf("ReadPlan = %q, %v", status, err)
	}
	if got.Method != http.MethodGet || got.URL.RequestURI() != "/api/oauth/profile" {
		t.Errorf("request = %s %s", got.Method, got.URL.RequestURI())
	}
	for header, want := range map[string]string{
		"Authorization": "Bearer tok-123", "anthropic-beta": oauthBeta, "Accept": "application/json", "User-Agent": userAgent,
	} {
		if got.Header.Get(header) != want {
			t.Errorf("%s = %q, want %q", header, got.Header.Get(header), want)
		}
	}
	if NewHTTPPlanReader().Endpoint != "https://api.anthropic.com/api/oauth/profile" {
		t.Errorf("the production endpoint = %q", NewHTTPPlanReader().Endpoint)
	}
}

// I-9: the body names a person, their e-mail and their organization. Whatever
// goes wrong, no error carries any of it, nor the token; and what is not a
// status word is no answer at all, so that nothing else can be kept.
func TestPlanReaderFailsWithoutSayingWhatItRead(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"refused", 401, sampleProfile, "http-401"},
		{"too-many", 429, sampleProfile, "http-429"},
		{"broken", 500, sampleProfile, "http-500"},
		{"not-json", 200, "secret@example.invalid", "bad-response"},
		{"no-organization", 200, `{"account":{"email":"secret@example.invalid"}}`, "bad-response"},
		{"no-status", 200, strings.Replace(sampleProfile, "%STATUS%", "null", 1), "bad-response"},
		{"not-a-word", 200, strings.Replace(sampleProfile, "%STATUS%", `"secret@example.invalid"`, 1), "bad-response"},
		{"not-a-string", 200, strings.Replace(sampleProfile, "%STATUS%", `{"secret":"tok-123"}`, 1), "bad-response"},
	} {
		t.Run(c.name, func(t *testing.T) {
			reader := profileServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			status, err := reader.ReadPlan(context.Background(), "tok-123")
			if err == nil || status != "" || FailureCode(err) != c.code {
				t.Fatalf("ReadPlan = %q, %v (code %q), want code %q", status, err, FailureCode(err), c.code)
			}
			for _, secret := range []string{"secret", "Secret", "tok-123"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error carries %q: %v", secret, err)
				}
			}
		})
	}
}

func TestPlanReaderFollowsNoRedirect(t *testing.T) {
	hits := 0
	reader := profileServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	if _, err := reader.ReadPlan(context.Background(), "tok"); FailureCode(err) != "http-302" || hits != 1 {
		t.Errorf("err = %v after %d requests: the token went where nobody chose", err, hits)
	}
}

func TestOnlyFourWordsMeanThePlanEnded(t *testing.T) {
	for word, want := range map[string]bool{
		"canceled": true, "expired": true, "incomplete_expired": true, "unpaid": true,
		"active": false, "trialing": false, "past_due": false, "incomplete": false, "paused": false, "": false, "something_new": false,
	} {
		if got := (PlanState{Status: word}).Ended(); got != want {
			t.Errorf("%q ended = %v, want %v", word, got, want)
		}
	}
}

func TestThePlanIsAskedOnceADayAndHourlyOnceEnded(t *testing.T) {
	c := &Cache{}
	claims := func(at time.Duration) bool { return c.ClaimPlanRead(1, planNow.Add(at)) }
	if !claims(0) || claims(0) || claims(24*time.Hour-time.Second) || !claims(24*time.Hour) {
		t.Fatal("a plan never answered for is asked for once in 24 hours")
	}
	c.RecordPlan(1, "canceled", planNow.Add(24*time.Hour))
	if claims(25*time.Hour-time.Second) || !claims(25*time.Hour) || claims(25*time.Hour) {
		t.Error("an ended plan is asked for once an hour")
	}
	c.RecordPlan(1, "active", planNow.Add(25*time.Hour))
	if claims(26*time.Hour) || claims(49*time.Hour-time.Second) || !claims(49*time.Hour) {
		t.Error("a plan back to active is asked for once in 24 hours again")
	}
	if !c.ClaimPlanRead(2, planNow) {
		t.Error("another account waits for the first one's turn")
	}
}

// A claim is not an answer: a read that fails after it leaves the last answer,
// and the usage reads around it leave the plan alone.
func TestAFailedPlanReadChangesNothing(t *testing.T) {
	c := &Cache{}
	c.ClaimPlanRead(1, planNow)
	c.RecordPlan(1, "canceled", planNow)
	c.ClaimPlanRead(1, planNow.Add(2*time.Hour))
	c.Record(1, Reading{}, &StatusError{Status: 403}, planNow.Add(2*time.Hour))
	c.Record(1, Reading{ReadAt: planNow}, nil, planNow.Add(3*time.Hour))
	c.Refuse(1, planNow)
	c.Resume(1)
	usage, _ := c.Of(1)
	if !usage.Plan.Ended() || !usage.Plan.ReadAt.Equal(planNow) {
		t.Errorf("plan = %+v, want the first answer", usage.Plan)
	}
	c.Forget(1)
	if usage, ok := c.Of(1); ok || usage.Plan.Ended() {
		t.Error("a forgotten account keeps its plan's state")
	}
}

func TestThePlanStateSurvivesTheFile(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "quota.json")}
	err := s.Update(context.Background(), func(c *Cache) error {
		if !c.ClaimPlanRead(1, planNow) {
			return errors.New("not claimed")
		}
		c.RecordPlan(1, "unpaid", planNow)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if usage, _ := c.Of(1); usage.Plan != (PlanState{Status: "unpaid", ReadAt: planNow, AskedAt: planNow}) {
		t.Errorf("plan = %+v", usage.Plan)
	}
}

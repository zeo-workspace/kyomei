package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"
)

// profileEndpoint is where Claude Code reads whose login it holds. It also
// answers for an account whose usage can no longer be read, which is what
// tells a cancelled plan from an endpoint having a bad day.
const profileEndpoint = "https://api.anthropic.com/api/oauth/profile"

// A plan changes a few times a year, so one question a day is enough; an ended
// one is asked about hourly, because its account stays unused until the answer
// changes.
const (
	planEvery      = 24 * time.Hour
	endedPlanEvery = time.Hour
)

// endedPlans are the subscription states with nothing left to use. Any other
// word means nothing, past_due included: the plan still works while the
// payment is tried again.
var endedPlans = []string{"canceled", "expired", "incomplete_expired", "unpaid"}

// PlanState is what the endpoint last said of an account's plan.
type PlanState struct {
	// Status is its own word, "" while it never answered; ReadAt is when.
	Status string    `json:"status,omitempty"`
	ReadAt time.Time `json:"readAt,omitzero"`
	// AskedAt is the last question, answered or not: what ClaimPlanRead
	// counts from, so that an endpoint that fails is not asked at every poll.
	AskedAt time.Time `json:"askedAt,omitzero"`
}

// Ended answers whether the plan has nothing left to use.
func (p PlanState) Ended() bool { return slices.Contains(endedPlans, p.Status) }

// ClaimPlanRead answers whether account number's plan may be asked for at now,
// and takes the turn when it may: of two processes polling at once, one asks.
func (c *Cache) ClaimPlanRead(number int, now time.Time) bool {
	usage := c.Accounts[key(number)]
	every := planEvery
	if usage.Plan.Ended() {
		every = endedPlanEvery
	}
	if !usage.Plan.AskedAt.IsZero() && now.Before(usage.Plan.AskedAt.Add(every)) {
		return false
	}
	usage.Plan.AskedAt = now
	c.put(number, usage)

	return true
}

// RecordPlan keeps an answer. A read that failed records nothing: what was
// known before still holds.
func (c *Cache) RecordPlan(number int, status string, now time.Time) {
	usage := c.Accounts[key(number)]
	usage.Plan.Status, usage.Plan.ReadAt = status, now
	c.put(number, usage)
}

// PlanReader reads the state of one account's plan with its access token.
type PlanReader interface {
	ReadPlan(ctx context.Context, accessToken string) (status string, err error)
}

// HTTPPlanReader is the production PlanReader.
type HTTPPlanReader struct {
	Client   *http.Client
	Endpoint string
}

// NewHTTPPlanReader reads the real endpoint with the usage reader's bounded wait.
func NewHTTPPlanReader() *HTTPPlanReader {
	return &HTTPPlanReader{
		Client: &http.Client{
			Timeout: 20 * time.Second,
			// The token goes to the address above and to no other.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Endpoint: profileEndpoint,
	}
}

// planWord is the shape of a subscription status. Anything else is no answer:
// what is kept is printed and logged, and the body it came from names people.
var planWord = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)

// ReadPlan asks once. The body carries names and e-mails: one word of it is
// decoded, and neither the rest nor the token is in any error (I-9).
func (r *HTTPPlanReader) ReadPlan(ctx context.Context, accessToken string) (string, error) {
	raw, err := getAsAccount(ctx, r.Client, r.Endpoint, accessToken)
	if err != nil {
		return "", fmt.Errorf("reading the account's plan: %w", err)
	}
	var profile struct {
		Organization struct {
			Status string `json:"subscription_status"`
		} `json:"organization"`
	}
	if json.Unmarshal(raw, &profile) != nil || !planWord.MatchString(profile.Organization.Status) {
		return "", fmt.Errorf("reading the account's plan: %w (%d bytes)", ErrMalformedResponse, len(raw))
	}

	return profile.Organization.Status, nil
}

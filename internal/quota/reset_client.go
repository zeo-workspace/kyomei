package quota

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"
)

// The endpoint pair behind Claude Code's /limit-reset. It is documented
// nowhere: the shape comes from three open-source tools that use it (clauth,
// claudectl, sub2api, read 2026-12-24), and may change without notice.
//
// All three send Claude Code's own User-Agent, and claudectl records that the
// block is offered only to that client, from 2.1.301 on. kyomei says its own
// name instead, so an account may be answered no block at all: offering this
// to one client only is Anthropic's choice, and pretending to be it is not
// kyomei's to make. `kyomei resets` says so when it finds nothing.
const (
	anthropicOrigin = "https://api.anthropic.com"
	resetsPath      = "/api/oauth/usage?cedar_ember=1&skip_spend=1"
	resetProgram    = "cedar_ember"
)

// ErrResetNotSent is a request refused here, before anything left: an id of it
// has not the shape Claude Code sends.
var ErrResetNotSent = errors.New("quota: the reset request was not sent")

// ResetOutcome is what became of a request to use a reset.
type ResetOutcome string

// The server's outcomes, and the two it does not name itself: OutcomeRefused
// is an HTTP refusal of a first request, OutcomeUnknown everything that leaves
// open whether a reset was used.
const (
	OutcomeReset       ResetOutcome = "reset"
	OutcomeAlreadyUsed ResetOutcome = "already-used"
	OutcomeNotLimited  ResetOutcome = "not-limited"
	OutcomeCooldown    ResetOutcome = "cooldown"
	OutcomeIneligible  ResetOutcome = "ineligible"
	OutcomeUnavailable ResetOutcome = "unavailable"
	OutcomeRefused     ResetOutcome = "refused"
	OutcomeUnknown     ResetOutcome = "unknown"
)

var resetOutcomes = map[string]ResetOutcome{
	"reset":        OutcomeReset,
	"already_used": OutcomeAlreadyUsed,
	"not_limited":  OutcomeNotLimited,
	"cooldown":     OutcomeCooldown,
	"ineligible":   OutcomeIneligible,
	"unavailable":  OutcomeUnavailable,
}

// indeterminate are the reasons with which the server says it does not know
// itself, whatever result stands beside them.
var indeterminate = []string{"reset_unconfirmed", "stamp_indeterminate"}

// ResetRequest is one use of a banked reset. Sent again with the same three
// ids it is the same request, not another use.
type ResetRequest struct {
	OrganizationUUID string
	GrantID          string
	RequestID        string
}

// ResetAnswer is what the server answered to one.
type ResetAnswer struct {
	Outcome ResetOutcome
	// Reason is the server's own word, "" when it gave none; for an outcome
	// kyomei does not know, it is the outcome.
	Reason string
	// Left is what the grant still holds, nil when the answer does not say.
	Left          *int
	Cleared       []string
	CooldownUntil time.Time
}

// ResetClient reads an account's banked resets and uses one.
type ResetClient interface {
	Resets(ctx context.Context, accessToken string) (ResetStatus, error)
	// UseReset sends r once. An error leaves open whether it was carried out,
	// except ErrResetNotSent.
	UseReset(ctx context.Context, accessToken string, r ResetRequest) (ResetAnswer, error)
}

// HTTPResetClient is the production ResetClient.
type HTTPResetClient struct {
	Client *http.Client
	Origin string
}

// NewHTTPResetClient talks to the real endpoint with the reader's bounded wait.
func NewHTTPResetClient() *HTTPResetClient {
	return &HTTPResetClient{
		Client: &http.Client{
			Timeout: 20 * time.Second,
			// A redirect would send the token, and a use, to an address
			// nobody chose.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Origin: anthropicOrigin,
	}
}

var (
	organizationUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	resetRequestID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ValidOrganization answers whether uuid can go into the request's path.
func ValidOrganization(uuid string) bool { return organizationUUID.MatchString(uuid) }

// Resets asks for the account's banked resets. It uses nothing.
func (c *HTTPResetClient) Resets(ctx context.Context, accessToken string) (ResetStatus, error) {
	raw, err := c.do(ctx, http.MethodGet, resetsPath, accessToken, nil)
	if err != nil {
		return ResetStatus{}, err
	}

	return ParseResets(raw)
}

// UseReset sends one use, once.
func (c *HTTPResetClient) UseReset(ctx context.Context, accessToken string, r ResetRequest) (ResetAnswer, error) {
	switch {
	case !ValidOrganization(r.OrganizationUUID):
		return ResetAnswer{}, fmt.Errorf("%w: the organization id is not a UUID", ErrResetNotSent)
	case !resetGrantID.MatchString(r.GrantID), !resetRequestID.MatchString(r.RequestID):
		return ResetAnswer{}, fmt.Errorf("%w: the grant or request id has another shape than Claude Code's", ErrResetNotSent)
	}
	body, err := json.Marshal(map[string]string{"program": resetProgram, "grant_id": r.GrantID, "request_id": r.RequestID})
	if err != nil {
		return ResetAnswer{}, fmt.Errorf("%w: encoding it: %w", ErrResetNotSent, err)
	}
	raw, err := c.do(ctx, http.MethodPost, "/api/organizations/"+r.OrganizationUUID+"/reset_rate_limits", accessToken, body)
	if err != nil {
		return ResetAnswer{}, err
	}
	var reply struct {
		Result        string   `json:"result"`
		Reason        string   `json:"reason"`
		ResetsLeft    *int     `json:"resets_left"`
		Cleared       []string `json:"cleared"`
		CooldownUntil string   `json:"cooldown_until"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return ResetAnswer{}, fmt.Errorf("%w (%d bytes)", ErrMalformedResponse, len(raw))
	}
	answer := ResetAnswer{
		Outcome: resetOutcomes[reply.Result], Reason: plain(reply.Reason), Left: reply.ResetsLeft,
		Cleared: plainAll(reply.Cleared), CooldownUntil: parseTime(reply.CooldownUntil),
	}
	if slices.Contains(indeterminate, reply.Reason) {
		answer.Outcome = OutcomeUnknown
	}
	if answer.Outcome == "" {
		answer.Outcome, answer.Reason = OutcomeUnknown, plain(reply.Result)
	}

	return answer, nil
}

// do sends one request and answers a 200's body. No error carries the token,
// the body, or the address -- a use's names the organization (I-9).
func (c *HTTPResetClient) do(ctx context.Context, method, path, accessToken string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Origin+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: building it", ErrResetNotSent)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("anthropic-beta", oauthBeta)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		// Without it the transport cannot rewind the body, so it never sends
		// a use a second time by itself.
		req.GetBody = nil
	}

	resp, err := c.Client.Do(req)
	if err != nil {
		var located *url.Error
		if errors.As(err, &located) {
			err = located.Err
		}

		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, &RateLimitedError{RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	default:
		return nil, &StatusError{Status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, fmt.Errorf("%w: reading the answer: %w", ErrUnreachable, err)
	}

	return raw, nil
}

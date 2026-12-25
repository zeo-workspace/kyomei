package quota

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// usageEndpoint is where Claude Code reads an account's usage
// (`/api/oauth/usage`, seen in its binary and in claude-swap's reader).
const usageEndpoint = "https://api.anthropic.com/api/oauth/usage"

// oauthBeta is the beta header the endpoint requires of an OAuth bearer.
const oauthBeta = "oauth-2025-04-20"

// userAgent is what kyomei calls itself on every request it makes with an
// account's token.
const userAgent = "kyomei"

// ErrUnreachable reports a read that got no answer.
var ErrUnreachable = errors.New("quota: the usage endpoint could not be reached")

// RateLimitedError is a 429: the endpoint allows about 30 reads an hour per
// account and client (claude-swap, measured 2026-07-11), and the 0.43.0 Zeo
// incident was N projects polling one account. RetryAfter is the server's
// hint, zero when it gave none.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("quota: the usage endpoint answered 429 (retry after %s)", e.RetryAfter)
}

// StatusError is any other answer than 200 or 429. The body is never kept.
type StatusError struct {
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("quota: the usage endpoint answered status %d", e.Status)
}

// FailureCode names a failed read from a fixed vocabulary -- what the cache
// and the log keep, never a message or a body.
func FailureCode(err error) string {
	var limited *RateLimitedError
	var status *StatusError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &limited):
		return "http-429"
	case errors.As(err, &status):
		return "http-" + strconv.Itoa(status.Status)
	case errors.Is(err, ErrMalformedResponse):
		return "bad-response"
	default:
		return "unreachable"
	}
}

// Reader reads one account's usage with its access token.
type Reader interface {
	Read(ctx context.Context, accessToken string) (Reading, error)
}

// HTTPReader is the production Reader.
type HTTPReader struct {
	Client   *http.Client
	Endpoint string
	Now      func() time.Time
}

// NewHTTPReader reads the real endpoint with a bounded wait.
func NewHTTPReader() *HTTPReader {
	return &HTTPReader{Client: &http.Client{Timeout: 20 * time.Second}, Endpoint: usageEndpoint, Now: time.Now}
}

// Read asks the endpoint once. No error carries the token or the body (I-9).
func (r *HTTPReader) Read(ctx context.Context, accessToken string) (Reading, error) {
	raw, err := getAsAccount(ctx, r.Client, r.Endpoint, accessToken)
	if err != nil {
		return Reading{}, err
	}

	return Parse(raw, r.Now())
}

// getAsAccount asks endpoint once as the account the token belongs to, and
// answers a 200's body.
func getAsAccount(ctx context.Context, client *http.Client, endpoint, accessToken string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("quota: building the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("anthropic-beta", oauthBeta)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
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

// retryAfter reads Retry-After in seconds; a date or garbage is no hint.
func retryAfter(v string) time.Duration {
	seconds, err := strconv.Atoi(v)
	if err != nil || seconds <= 0 {
		return 0
	}

	return time.Duration(seconds) * time.Second
}

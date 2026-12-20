package refresh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// tokenEndpoint is Claude Code's OAuth token endpoint, measured in briefing 13
// §3.1. BR-2 keeps this literal in this package alone: one place renews.
const tokenEndpoint = "https://platform.claude.com/v1/oauth/token"

// clientID is Claude Code's public OAuth client id (briefing 13 §3.1). It is
// an identifier, not a secret: every Claude Code install sends it.
const clientID = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"

// ErrInvalidGrant reports a refresh token the server refused for good --
// already used, revoked or expired. Retrying cannot help; the account is
// quarantined until someone logs in again (ROADMAP 1.4).
var ErrInvalidGrant = errors.New("refresh: the refresh token was refused (invalid_grant)")

// ErrUnreachable reports a renewal that got no answer: DNS, a refused
// connection, a timeout, a body cut short. The next call may well succeed.
var ErrUnreachable = errors.New("refresh: the token endpoint could not be reached")

// ErrMalformedResponse reports a 200 whose body lacks a token or a lifetime.
var ErrMalformedResponse = errors.New("refresh: the token endpoint's answer lacks a token or a lifetime")

// EndpointError is an answer other than 200: its status and the error code
// the body named. Code is kept only when it reads as an OAuth error code
// (lower-case letters, digits, underscores); anything else -- a body that
// echoed a token, say -- is dropped, so neither Error nor FailureCode can
// carry it (I-9).
type EndpointError struct {
	Status   int
	Code     string
	terminal bool
}

func (e *EndpointError) Error() string {
	if e.terminal {
		return fmt.Sprintf("%v (status %d, %s)", ErrInvalidGrant, e.Status, e.Code)
	}

	return fmt.Sprintf("refresh: the token endpoint answered status %d (error %q)", e.Status, e.Code)
}

// Is makes a terminal refusal match ErrInvalidGrant.
func (e *EndpointError) Is(target error) bool { return e.terminal && target == ErrInvalidGrant }

// FailureCode names why a renewal failed, from a fixed vocabulary: the
// endpoint's OAuth error code when it gave a well-formed one, else
// http_<status>, unreachable, malformed_response or renew_failed. It is what
// the vault and the log keep -- never a message or a body.
func FailureCode(err error) string {
	var endpoint *EndpointError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &endpoint):
		if endpoint.Code != "" {
			return endpoint.Code
		}

		return fmt.Sprintf("http_%d", endpoint.Status)
	case errors.Is(err, ErrInvalidGrant):
		return "invalid_grant"
	case errors.Is(err, ErrUnreachable):
		return "unreachable"
	case errors.Is(err, ErrMalformedResponse):
		return "malformed_response"
	default:
		return "renew_failed"
	}
}

// oauthCode returns code when it has the shape of an OAuth error code, and
// "" otherwise. 40 characters is twice the longest code the community
// catalogue lists (briefing 13).
func oauthCode(code string) string {
	if code == "" || len(code) > 40 || code[0] < 'a' || code[0] > 'z' {
		return ""
	}
	for _, c := range code {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return ""
		}
	}

	return code
}

// Grant is a renewal's result: a new access token and the refresh token that
// replaces the one just consumed (single-use, so it must be persisted, I-12).
type Grant struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
	// LoginExpiresAt is when the new refresh token stops working, zero when
	// the answer does not say.
	LoginExpiresAt time.Time
}

// Renewer renews a refresh token. The HTTP client implements it; tests pass a
// fake, so no test ever reaches the real endpoint.
type Renewer interface {
	Renew(ctx context.Context, refreshToken string) (Grant, error)
}

// HTTPRenewer is the production Renewer.
type HTTPRenewer struct {
	Client   *http.Client
	Endpoint string
	Now      func() time.Time
}

// NewHTTPRenewer returns a renewer for the real endpoint with a bounded wait:
// a hung renewal would hold the vault lock (ROADMAP 1.1.1).
func NewHTTPRenewer() *HTTPRenewer {
	return &HTTPRenewer{
		Client:   &http.Client{Timeout: 30 * time.Second},
		Endpoint: tokenEndpoint,
		Now:      time.Now,
	}
}

type tokenRequest struct {
	GrantType    string `json:"grant_type"`
	RefreshToken string `json:"refresh_token"`
	ClientID     string `json:"client_id"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	// RefreshExpiresIn is optional. The name is the one Claude Code 2.1.353
	// carries; the renewal event says whether the endpoint sent it.
	RefreshExpiresIn int64  `json:"refresh_token_expires_in"`
	Error            string `json:"error"`
}

// terminalErrors are the error codes that mean the token family is gone for
// this refresh token (briefing 13, the community catalogue's matcher).
var terminalErrors = map[string]bool{
	"invalid_grant":         true,
	"invalid_refresh_token": true,
	"refresh_token_reused":  true,
}

// Renew exchanges refreshToken. The body is JSON, not form-encoded -- that is
// what this endpoint accepts (briefing 13 §3.1). No error carries a token or
// the response body (I-9): only the status and the error code.
func (r *HTTPRenewer) Renew(ctx context.Context, refreshToken string) (Grant, error) {
	body, err := json.Marshal(tokenRequest{
		GrantType:    "refresh_token",
		RefreshToken: refreshToken,
		ClientID:     clientID,
	})
	if err != nil {
		return Grant{}, fmt.Errorf("refresh: encoding the request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(body))
	if err != nil {
		return Grant{}, fmt.Errorf("refresh: building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := r.Client.Do(req)
	if err != nil {
		return Grant{}, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return Grant{}, fmt.Errorf("%w: reading the response (status %d): %w", ErrUnreachable, resp.StatusCode, err)
	}

	var parsed tokenResponse
	// A body that is not JSON is an answer without a code; the status still
	// classifies it, so the decoding error carries nothing worth keeping.
	_ = json.Unmarshal(raw, &parsed)
	if resp.StatusCode != http.StatusOK {
		return Grant{}, &EndpointError{
			Status:   resp.StatusCode,
			Code:     oauthCode(parsed.Error),
			terminal: terminalErrors[parsed.Error],
		}
	}
	if parsed.AccessToken == "" || parsed.RefreshToken == "" || parsed.ExpiresIn <= 0 {
		return Grant{}, fmt.Errorf("%w (%d bytes)", ErrMalformedResponse, len(raw))
	}

	grant := Grant{
		AccessToken:  parsed.AccessToken,
		RefreshToken: parsed.RefreshToken,
		ExpiresAt:    r.Now().Add(time.Duration(parsed.ExpiresIn) * time.Second),
	}
	if parsed.RefreshExpiresIn > 0 {
		grant.LoginExpiresAt = r.Now().Add(time.Duration(parsed.RefreshExpiresIn) * time.Second)
	}

	return grant, nil
}

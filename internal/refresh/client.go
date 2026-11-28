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

// Grant is a renewal's result: a new access token and the refresh token that
// replaces the one just consumed (single-use, so it must be persisted, I-12).
type Grant struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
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
	Error        string `json:"error"`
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
		return Grant{}, fmt.Errorf("refresh: calling the token endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return Grant{}, fmt.Errorf("refresh: reading the response (status %d): %w", resp.StatusCode, err)
	}

	var parsed tokenResponse
	_ = json.Unmarshal(raw, &parsed)
	if resp.StatusCode != http.StatusOK {
		if terminalErrors[parsed.Error] {
			return Grant{}, fmt.Errorf("%w (status %d, %s)", ErrInvalidGrant, resp.StatusCode, parsed.Error)
		}

		return Grant{}, fmt.Errorf("refresh: the token endpoint answered status %d (error %q)", resp.StatusCode, parsed.Error)
	}
	if parsed.AccessToken == "" || parsed.RefreshToken == "" || parsed.ExpiresIn <= 0 {
		return Grant{}, fmt.Errorf("refresh: the token endpoint's answer lacks a token or a lifetime (%d bytes)", len(raw))
	}

	return Grant{
		AccessToken:  parsed.AccessToken,
		RefreshToken: parsed.RefreshToken,
		ExpiresAt:    r.Now().Add(time.Duration(parsed.ExpiresIn) * time.Second),
	}, nil
}

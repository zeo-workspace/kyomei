package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrPending reports a member the operator has not approved yet.
var ErrPending = errors.New("mesh: the operator has not approved this member yet")

// ErrRefused reports a member the coordinator does not know: revoked, or a
// join that expired before approval.
var ErrRefused = errors.New("mesh: the coordinator does not know this member (revoked, or the join expired)")

// maxResponse bounds what the member reads back. A team's badges are a few
// kilobytes; anything near this is not a kyomei coordinator.
const maxResponse = 1 << 20

// Client is the member's side of the wire.
type Client struct {
	// BaseURL is the coordinator, e.g. https://kyomei.example.com.
	BaseURL  string
	MemberID string
	Keys     MemberKeys

	// AccessID and AccessSecret are a Cloudflare Access service token, sent
	// as CF-Access-Client-Id / CF-Access-Client-Secret when set. They get the
	// request past Cloudflare's edge; they prove nothing to the coordinator,
	// which checks the signature.
	AccessID     string
	AccessSecret string

	HTTP *http.Client
	Now  func() time.Time
}

// NewClient validates baseURL: https, or http only to a loopback address --
// a plain-HTTP coordinator elsewhere would show the member's Access secret to
// the network.
func NewClient(baseURL string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("mesh: %q is not a coordinator address", baseURL)
	}
	host := u.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return nil, fmt.Errorf("mesh: %q must be https (plain http only to localhost)", baseURL)
	}

	return &Client{BaseURL: u.String(), HTTP: &http.Client{Timeout: WaitFor + 30*time.Second}, Now: time.Now}, nil
}

// Join asks to become a member. The answer carries the pairing code.
func (c *Client) Join(ctx context.Context, name string) (JoinResponse, error) {
	body, err := json.Marshal(JoinRequest{Name: name, SignPub: c.Keys.SignPublic(), EncPub: c.Keys.EncPublic()})
	if err != nil {
		return JoinResponse{}, err
	}
	var out JoinResponse
	_, err = c.do(ctx, http.MethodPost, PathJoin, body, false, &out)

	return out, err
}

// Badges fetches every badge this member may hold.
func (c *Client) Badges(ctx context.Context) (BadgesResponse, error) {
	var out BadgesResponse
	protocol, err := c.do(ctx, http.MethodGet, PathBadges, nil, true, &out)
	out.Protocol = protocol

	return out, err
}

// Wait holds until the member's badges move past version, or WaitFor passes.
func (c *Client) Wait(ctx context.Context, version string) (WaitResponse, error) {
	var out WaitResponse
	_, err := c.do(ctx, http.MethodGet, PathWait+"?version="+url.QueryEscape(version), nil, true, &out)

	return out, err
}

// Ready reads /readyz; the startup guard uses it to ask whether another
// coordinator already answers at this address.
func (c *Client) Ready(ctx context.Context) (Ready, error) {
	var out Ready
	_, err := c.do(ctx, http.MethodGet, PathReadyz, nil, false, &out)

	return out, err
}

// do sends one request and answers the protocol the coordinator declared.
// Under /v1/ a coordinator below MinProtocol is refused before its answer is
// read; the probes are asked of a coordinator of any age.
func (c *Client) do(ctx context.Context, method, path string, body []byte, signed bool, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("mesh: building %s %s: %w", method, path, err)
	}
	req.Header.Set(ProtocolHeader, strconv.Itoa(Protocol))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.AccessID != "" {
		req.Header.Set("CF-Access-Client-Id", c.AccessID)
		req.Header.Set("CF-Access-Client-Secret", c.AccessSecret)
	}
	if signed {
		if err := Sign(req, body, c.MemberID, c.Keys.Sign, c.Now()); err != nil {
			return 0, err
		}
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("mesh: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return 0, fmt.Errorf("mesh: reading %s %s: %w", method, path, err)
	}
	protocol := ProtocolOf(resp.Header)
	tooOld := strings.HasPrefix(path, "/v1/") && protocol < MinProtocol

	if resp.StatusCode/100 != 2 {
		var e ErrorBody
		_ = json.Unmarshal(raw, &e)
		if e.Error.Code == "" {
			// Not the coordinator answering: Cloudflare's own page (403 from
			// Access, 502/530 with the tunnel down) or a proxy in between.
			return 0, fmt.Errorf("mesh: %s %s: HTTP %d from something other than the coordinator (Cloudflare Access refused, or the tunnel is down)", method, path, resp.StatusCode)
		}
		switch {
		case tooOld:
			return protocol, fmt.Errorf("%w: it speaks protocol %d, this machine needs %d", ErrCoordinatorTooOld, protocol, MinProtocol)
		case e.Error.Code == CodePending:
			return protocol, ErrPending
		case e.Error.Code == CodeUnknownMember:
			return protocol, ErrRefused
		case e.Error.Code == CodeUpgradeRequired:
			return protocol, fmt.Errorf("%w: %s", ErrUpgradeRequired, e.Error.Message)
		}

		return protocol, fmt.Errorf("mesh: %s %s: HTTP %d %s: %s", method, path, resp.StatusCode, e.Error.Code, e.Error.Message)
	}
	if tooOld {
		return protocol, fmt.Errorf("%w: it speaks protocol %d, this machine needs %d", ErrCoordinatorTooOld, protocol, MinProtocol)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return protocol, fmt.Errorf("mesh: decoding %s %s: %w", method, path, err)
	}

	return protocol, nil
}

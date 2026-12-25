package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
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

// ErrInviteRefused reports an invite the coordinator did not accept: expired,
// already used, or opened with the wrong code.
var ErrInviteRefused = errors.New("mesh: the coordinator did not accept the invite: it expired, was already used, or the code was wrong")

// ErrNotTheCoordinator reports an answer that is not signed by the key this
// member pinned when it joined by invite: something else is answering at the
// coordinator's address.
var ErrNotTheCoordinator = errors.New("mesh: the answer is not signed by the coordinator this machine was invited to; refusing it")

// ErrRefused reports a member the coordinator does not know: revoked, or a
// join that expired before approval.
var ErrRefused = errors.New("mesh: the coordinator does not know this member (revoked, or the join expired)")

// AnswerError is a coordinator's own refusal: a code to act on and a sentence.
type AnswerError struct {
	Status  int
	Code    string
	Message string
	// Delegated: a successor said it, not the coordinator itself. What it does
	// not know, the coordinator may.
	Delegated bool
}

func (e *AnswerError) Error() string {
	return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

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

	// CoordinatorPub, when set, is the key every answer under /v1/ must be
	// signed with (SignAnswer). An invite carries it; a member that joined
	// by address has none and trusts the transport, as before.
	CoordinatorPub ed25519.PublicKey
	// Successors, when not nil, are the only other keys an answer may be signed
	// with, whatever permission it shows: the coordinator asking one of its
	// own knows better than a permission it gave weeks ago.
	Successors []ed25519.PublicKey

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

// JoinWithInvite redeems an invite: proof is JoinProof over this client's
// keys under the invite's proof key. The name is the invite's.
func (c *Client) JoinWithInvite(ctx context.Context, inviteID string, proof []byte) (JoinResponse, error) {
	body, err := json.Marshal(JoinRequest{SignPub: c.Keys.SignPublic(), EncPub: c.Keys.EncPublic(), InviteID: inviteID, Proof: proof})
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
	protocol, signer, err := c.ask(ctx, http.MethodGet, PathBadges, nil, true, &out)
	out.Protocol, out.Delegated = protocol, signer != nil && !signer.Equal(c.CoordinatorPub)

	return out, err
}

// Wait holds until the member's badges move past version, or WaitFor passes.
func (c *Client) Wait(ctx context.Context, version string) (WaitResponse, error) {
	var out WaitResponse
	_, err := c.do(ctx, http.MethodGet, PathWait+"?version="+url.QueryEscape(version), nil, true, &out)

	return out, err
}

// Quota reads the usage of this member's accounts from the coordinator.
func (c *Client) Quota(ctx context.Context) (QuotaResponse, error) {
	var out QuotaResponse
	_, err := c.do(ctx, http.MethodGet, PathQuota, nil, true, &out)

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
	protocol, _, err := c.ask(ctx, method, path, body, signed, out)

	return protocol, err
}

// signerOf answers whose signature an answer carries: the pinned coordinator's,
// one of its successors', or nil for nobody this client trusts.
func (c *Client) signerOf(h http.Header, status int, nonce string, body []byte) ed25519.PublicKey {
	if VerifyAnswer(h, c.CoordinatorPub, status, nonce, body) {
		return c.CoordinatorPub
	}
	if c.Successors == nil {
		return verifyDelegated(h, c.CoordinatorPub, c.Now(), status, nonce, body)
	}
	for _, key := range c.Successors {
		if VerifyAnswer(h, key, status, nonce, body) {
			return key
		}
	}

	return nil
}

// ask is do, and also answers who signed: nil without a pinned key.
func (c *Client) ask(ctx context.Context, method, path string, body []byte, signed bool, out any) (int, ed25519.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("mesh: building %s %s: %w", method, path, err)
	}
	req.Header.Set(ProtocolHeader, strconv.Itoa(Protocol))
	rawNonce := make([]byte, 16)
	if _, err := rand.Read(rawNonce); err != nil {
		return 0, nil, fmt.Errorf("mesh: generating a nonce: %w", err)
	}
	nonce := hex.EncodeToString(rawNonce)
	req.Header.Set(NonceHeader, nonce)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.AccessID != "" {
		req.Header.Set("CF-Access-Client-Id", c.AccessID)
		req.Header.Set("CF-Access-Client-Secret", c.AccessSecret)
	}
	if signed {
		if err := Sign(req, body, c.MemberID, c.Keys.Sign, c.Now()); err != nil {
			return 0, nil, err
		}
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("mesh: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return 0, nil, fmt.Errorf("mesh: reading %s %s: %w", method, path, err)
	}
	protocol := ProtocolOf(resp.Header)
	underV1 := strings.HasPrefix(path, "/v1/")
	tooOld := underV1 && protocol < MinProtocol
	// Checked only on an answer shaped like the coordinator's: an edge page
	// is reported as what it is, and a too-old coordinator signs nothing.
	var signer ed25519.PublicKey
	if underV1 && !tooOld && c.CoordinatorPub != nil {
		signer = c.signerOf(resp.Header, resp.StatusCode, nonce, raw)
	}
	impostor := underV1 && !tooOld && c.CoordinatorPub != nil && signer == nil
	delegated := signer != nil && !signer.Equal(c.CoordinatorPub)

	if resp.StatusCode/100 != 2 {
		var e ErrorBody
		_ = json.Unmarshal(raw, &e)
		if e.Error.Code == "" && resp.StatusCode == http.StatusNotFound && resp.Header.Get(ProtocolHeader) != "" && !impostor {
			// A coordinator's own 404, not an edge page: it says its protocol.
			return protocol, signer, fmt.Errorf("%w: %s %s", ErrNotServed, method, path)
		}
		if e.Error.Code == "" {
			// Not the coordinator answering: Cloudflare's own page (403 from
			// Access, 502/530 with the tunnel down) or a proxy in between.
			return 0, nil, fmt.Errorf("mesh: %s %s: HTTP %d from something other than the coordinator (Cloudflare Access refused, or the tunnel is down)", method, path, resp.StatusCode)
		}
		switch {
		case tooOld:
			return protocol, signer, fmt.Errorf("%w: it speaks protocol %d, this machine needs %d", ErrCoordinatorTooOld, protocol, MinProtocol)
		case impostor:
			return protocol, signer, ErrNotTheCoordinator
		case e.Error.Code == CodeInviteRefused:
			return protocol, signer, ErrInviteRefused
		case delegated:
			// Never ErrRefused or ErrPending: a successor knows the members it
			// serves and no others, and those two end a member's service.
		case e.Error.Code == CodePending:
			return protocol, signer, ErrPending
		case e.Error.Code == CodeUnknownMember:
			return protocol, signer, ErrRefused
		case e.Error.Code == CodeUpgradeRequired:
			return protocol, signer, fmt.Errorf("%w: %s", ErrUpgradeRequired, e.Error.Message)
		}

		return protocol, signer, fmt.Errorf("mesh: %s %s: %w", method, path, &AnswerError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message, Delegated: delegated})
	}
	if tooOld {
		return protocol, signer, fmt.Errorf("%w: it speaks protocol %d, this machine needs %d", ErrCoordinatorTooOld, protocol, MinProtocol)
	}
	if impostor {
		return protocol, signer, ErrNotTheCoordinator
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return protocol, signer, fmt.Errorf("mesh: decoding %s %s: %w", method, path, err)
	}

	return protocol, signer, nil
}

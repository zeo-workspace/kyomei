package mesh

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/json"
	"fmt"
	"time"
	"unicode"
)

// The JSON shapes on the wire, version 1. Every path starts with /v1/.
const (
	PathJoin    = "/v1/join"
	PathBadges  = "/v1/badges"
	PathWait    = "/v1/wait"
	PathQuota   = "/v1/quota"
	PathHealthz = "/healthz"
	PathReadyz  = "/readyz"

	// WaitFor is how long the coordinator holds a /v1/wait open. It stays
	// under Cloudflare's 100-second limit on a proxied response, measured
	// from the request; a longer hold would be cut as a 524.
	WaitFor = 90 * time.Second

	// MaxNameLen bounds a member's name: it is shown to the operator and
	// written into logs, nothing more.
	MaxNameLen = 64
)

// JoinRequest is what `kyomei join` sends. It is the one unsigned request:
// the coordinator does not know the key yet, which is what the pairing code
// is for.
type JoinRequest struct {
	Name    string `json:"name"`
	SignPub []byte `json:"signPub"`
	EncPub  []byte `json:"encPub"`
	// InviteID and Proof redeem an invite (invite.go): the proof stands in
	// for the pairing code, and the name is the invite's.
	InviteID string `json:"inviteId,omitempty"`
	Proof    []byte `json:"proof,omitempty"`
}

// JoinResponse names the member and its pairing code. Approved is true when
// an invite let it in at once; otherwise it waits for the operator.
type JoinResponse struct {
	MemberID string `json:"memberId"`
	Code     string `json:"code"`
	Approved bool   `json:"approved,omitempty"`
}

// BadgesResponse carries every badge the member may hold, each sealed to it.
type BadgesResponse struct {
	// Protocol is the coordinator's, read from the answer's header by the
	// client; BadgeInfo needs it to open the badges.
	Protocol int `json:"-"`
	// Delegated: a successor answered in the coordinator's name. Set by the
	// client.
	Delegated bool          `json:"-"`
	Epoch     uint64        `json:"epoch"`
	Version   string        `json:"version"`
	Badges    []SealedBadge `json:"badges"`
	// Unavailable lists the member's accounts that got no badge this time --
	// quarantined, exported, or unable to renew -- by number and reason code,
	// so the member can say why instead of going silent.
	Unavailable []Unavailable `json:"unavailable"`
}

// SealedBadge is one account's badge, opened only by the member's key.
type SealedBadge struct {
	Account   int       `json:"account"`
	ExpiresAt time.Time `json:"expiresAt"`
	Sealed    []byte    `json:"sealed"`
}

// Unavailable is an assigned account the coordinator could not serve.
type Unavailable struct {
	Account int    `json:"account"`
	Code    string `json:"code"`
}

// BadgePayload is what a SealedBadge holds once opened: the claudeAiOauth
// block without its refresh token (I-2) and the oauthAccount block (I-8).
type BadgePayload struct {
	Account   int             `json:"account"`
	Email     string          `json:"email,omitempty"`
	OAuth     json.RawMessage `json:"oauth"`
	Identity  json.RawMessage `json:"identity,omitempty"`
	ExpiresAt time.Time       `json:"expiresAt"`
	Epoch     uint64          `json:"epoch"`
}

// QuotaResponse is the usage of the accounts a member is assigned, as the
// coordinator last read it. A member never asks the provider itself: many
// members polling one busy account is how a 429 starts.
type QuotaResponse struct {
	Accounts []AccountQuota `json:"accounts"`
}

// AccountQuota is one assigned account as a swap decision needs it.
type AccountQuota struct {
	Account int `json:"account"`
	// Eligible is false for an account that cannot be handed out now:
	// quarantined, exported, or on a plan that ended.
	Eligible bool `json:"eligible"`
	// PlanEnded (after 0.12.0) says a folder on the account should leave it;
	// PlanEndsAt is the operator's date for the plan's end. An older
	// coordinator sends neither, and an older member ignores both.
	PlanEnded  bool      `json:"planEnded,omitempty"`
	PlanEndsAt time.Time `json:"planEndsAt,omitzero"`
	// Plan is the subscription and tier as one string, "" when unknown; a
	// folder is only moved between accounts on the same plan.
	Plan string `json:"plan,omitempty"`
	// Sessions is how many live Claude Code sessions the coordinator knows of
	// on the account.
	Sessions int `json:"sessions,omitempty"`
	// Reading is the coordinator's quota.Reading as JSON, absent when the
	// account was never read. Opaque here: this package knows the wire, not
	// what a usage window is.
	Reading json.RawMessage `json:"reading,omitempty"`
}

// WaitResponse answers a long-poll: whether the member's badges changed.
type WaitResponse struct {
	Changed bool   `json:"changed"`
	Version string `json:"version"`
	Epoch   uint64 `json:"epoch"`
}

// Ready is /readyz. It answers 200 whenever the process serves, even with no
// account at all (I-13): an empty pool is a state to report, not a crash a
// supervisor should restart.
type Ready struct {
	Status   string `json:"status"`
	Epoch    uint64 `json:"epoch"`
	Accounts int    `json:"accounts"`
	Members  int    `json:"members"`
	// LastCheckAt is when the renewal loop last ran: a coordinator that was
	// suspended shows it here before anyone reports an expired badge.
	LastCheckAt *time.Time `json:"lastCheckAt,omitempty"`
}

// ErrorBody is every non-2xx answer.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail is a stable code and a sentence for a human.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes a member acts on.
const (
	CodePending       = "pending"
	CodeUnknownMember = "unknown-member"
	CodeBadSignature  = "bad-signature"
	CodeBadRequest    = "bad-request"
	CodeTooMany       = "too-many-requests"
	// CodeUpgradeRequired: the member's protocol is below the coordinator's
	// minimum. The message names the release to upgrade to.
	CodeUpgradeRequired = "upgrade-required"
	// CodeInviteRefused: the invite is unknown, expired, used, or the proof
	// did not verify. One code for all four.
	CodeInviteRefused = "invite-refused"
	CodeInternal      = "internal"
)

// BadgeInfo binds a sealed badge to one member, one epoch and the protocol the
// coordinator declared: sealed for another, it does not open. The protocol is
// in it because the answer's header is not signed -- a header altered on the
// way gives a badge that fails here instead of one accepted from a coordinator
// below the member's minimum.
func BadgeInfo(protocol int, epoch uint64, memberID string) []byte {
	return fmt.Appendf(nil, "kyomei-badge-v2|%d|%d|%s", protocol, epoch, memberID)
}

// Badge sealing is HPKE, RFC 9180, from the standard library: DHKEM(X25519),
// HKDF-SHA256, AES-256-GCM. The transport -- a Cloudflare tunnel terminates
// TLS -- carries only this ciphertext.

// SealBadge encrypts payload to the member's X25519 public key.
func SealBadge(encPub, info []byte, payload BadgePayload) ([]byte, error) {
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("mesh: encoding a badge: %w", err)
	}
	pub, err := ecdh.X25519().NewPublicKey(encPub)
	if err != nil {
		return nil, fmt.Errorf("mesh: the member's badge key: %w", err)
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("mesh: the member's badge key: %w", err)
	}

	return hpke.Seal(pk, hpke.HKDFSHA256(), hpke.AES256GCM(), info, plaintext)
}

// OpenBadge decrypts a sealed badge with the member's private key.
func OpenBadge(priv *ecdh.PrivateKey, info, sealed []byte) (BadgePayload, error) {
	k, err := hpke.NewDHKEMPrivateKey(priv)
	if err != nil {
		return BadgePayload{}, fmt.Errorf("mesh: the badge key: %w", err)
	}
	plaintext, err := hpke.Open(k, hpke.HKDFSHA256(), hpke.AES256GCM(), info, sealed)
	if err != nil {
		return BadgePayload{}, fmt.Errorf("mesh: a badge did not open with this member's key: %w", err)
	}
	var payload BadgePayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return BadgePayload{}, fmt.Errorf("mesh: decoding a badge: %w", err)
	}

	return payload, nil
}

// ValidMemberName reports whether name can be a member's: 1 to MaxNameLen
// printable characters.
func ValidMemberName(name string) bool {
	if name == "" || len([]rune(name)) > MaxNameLen {
		return false
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return false
		}
	}

	return true
}

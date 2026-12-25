package mesh

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Succession is the one exchange that carries refresh tokens: between the
// coordinator and the members its operator made successors
// (docs/TEAM-MEMBER-PROPOSAL.md §10.7). Each copy is sealed to the one machine
// it is for, so neither the tunnel nor the arbiter's route can read it.
const (
	// PathSuccession: GET answers a successor its copy; POST takes from a
	// successor the accounts it renewed while the coordinator was away.
	PathSuccession = "/v1/succession"
	// PathHandback is the coordinator asking the successor that holds the
	// baton to stop.
	PathHandback = "/v1/handback"
	// PathProbe answers whether this machine holds the baton. The arbiter does
	// not forward it: a successor asks it of itself, through its own tunnel, to
	// learn whether members would reach it.
	PathProbe = "/v1/probe"

	// MaxSuccessionBody bounds a sealed copy: some 3 kB an account.
	MaxSuccessionBody = 512 << 10

	// LeaderID is what the coordinator calls itself when it asks a successor.
	// A member's own id is 24 hexadecimal digits, so none can have it.
	LeaderID = "leader"
)

// Codes of the exchange.
const (
	CodeNotSuccessor = "not-a-successor"
	// CodeCopyBehind: the coordinator does not have the latest copies yet.
	CodeCopyBehind = "copy-behind"
	// CodeStandingBy: this machine does not hold the baton.
	CodeStandingBy = "standing-by"
)

// AccountCopy is one account with its refresh token.
type AccountCopy struct {
	Number      int             `json:"number"`
	Version     uint64          `json:"version"`
	Alias       string          `json:"alias,omitempty"`
	Email       string          `json:"email,omitempty"`
	AccountUUID string          `json:"accountUuid"`
	OAuth       json.RawMessage `json:"oauth"`
	Identity    json.RawMessage `json:"identity,omitempty"`
	// Quarantined: its refresh token was refused; a login repairs it.
	Quarantined bool `json:"quarantined,omitempty"`
	// Behind: the sender knows that this is not the current login.
	Behind        bool       `json:"behind,omitempty"`
	LastRenewedAt *time.Time `json:"lastRenewedAt,omitempty"`
}

// MemberCopy is a member as the successor has to serve it: public keys only.
type MemberCopy struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code"`
	SignPub   []byte `json:"signPub"`
	EncPub    []byte `json:"encPub"`
	Accounts  []int  `json:"accounts"`
	Successor []int  `json:"successor,omitempty"`
	Person    string `json:"person,omitempty"`
}

// LeaderKeys are the coordinator's public keys: SignPub is the one members
// pin, EncPub the one returned copies are sealed to.
type LeaderKeys struct {
	SignPub []byte `json:"signPub"`
	EncPub  []byte `json:"encPub"`
}

// SuccessionCopy is what travels sealed.
type SuccessionCopy struct {
	Epoch    uint64        `json:"epoch"`
	SentAt   time.Time     `json:"sentAt"`
	Accounts []AccountCopy `json:"accounts"`
	Members  []MemberCopy  `json:"members,omitempty"`
	Leader   LeaderKeys    `json:"leader,omitzero"`
	// ArbiterID is the arbiter the versions are from. A copy with a version
	// from another one is not older or newer: it cannot be compared.
	ArbiterID string `json:"arbiterId,omitempty"`
	// Unsettled: the sender waits for a newer login itself, so an account
	// missing here is not one to delete.
	Unsettled bool `json:"unsettled,omitempty"`
	// Delegation lets the receiver answer for the coordinator. Only the
	// coordinator can give one, so a copy that comes from another successor
	// has none.
	Delegation *Delegation `json:"delegation,omitempty"`
}

// SuccessionResponse answers GET PathSuccession.
type SuccessionResponse struct {
	Epoch uint64 `json:"epoch"`
	// Version is what PathWait compares: it moves with every renewal.
	Version string `json:"version"`
	// Signer is whose signature the answer carried. The client sets it: the
	// machine that answers is not asked who it is.
	Signer ed25519.PublicKey `json:"-"`
	// OfferKey is what the answering machine takes offers sealed to.
	OfferKey []byte `json:"offerKey"`
	Sealed   []byte `json:"sealed"`
}

// SuccessionOffer is the body of POST PathSuccession.
type SuccessionOffer struct {
	Sealed []byte `json:"sealed"`
}

// SuccessionTaken answers an offer: how many accounts were newer and kept.
type SuccessionTaken struct {
	Taken int `json:"taken"`
}

// ProbeResponse answers PathProbe.
type ProbeResponse struct {
	Holding bool `json:"holding"`
}

// HandbackRequest names the version of each account the coordinator already
// has, by vault.Account.CopyID.
type HandbackRequest struct {
	Versions map[string]uint64 `json:"versions"`
}

// successionInfo binds a sealed copy to its direction, its receiver and the
// epoch: a copy captured on the way opens nowhere else.
func successionInfo(kind string, epoch uint64, memberID string) []byte {
	return fmt.Appendf(nil, "kyomei-succession-v1|%d|%s|%d|%s", Protocol, kind, epoch, memberID)
}

// SealSuccession seals a copy for member to its key.
func SealSuccession(encPub []byte, member string, copied SuccessionCopy) ([]byte, error) {
	return sealSuccession(encPub, successionInfo("copy", copied.Epoch, member), copied)
}

// OpenSuccession opens what SealSuccession sealed.
func OpenSuccession(priv *ecdh.PrivateKey, member string, epoch uint64, sealed []byte) (SuccessionCopy, error) {
	copied, err := openSuccession(priv, successionInfo("copy", epoch, member), sealed)
	if err == nil && copied.Epoch != epoch {
		return SuccessionCopy{}, fmt.Errorf("mesh: the copy is from epoch %d, its answer says %d", copied.Epoch, epoch)
	}

	return copied, err
}

// SealOffer seals what member renewed to the coordinator.
func SealOffer(encPub []byte, member string, copied SuccessionCopy) ([]byte, error) {
	return sealSuccession(encPub, successionInfo("offer", 0, member), copied)
}

// OpenOffer opens what SealOffer sealed.
func OpenOffer(priv *ecdh.PrivateKey, member string, sealed []byte) (SuccessionCopy, error) {
	return openSuccession(priv, successionInfo("offer", 0, member), sealed)
}

func sealSuccession(encPub, info []byte, copied SuccessionCopy) ([]byte, error) {
	plaintext, err := json.Marshal(copied)
	if err != nil {
		return nil, fmt.Errorf("mesh: encoding a copy: %w", err)
	}
	pub, err := ecdh.X25519().NewPublicKey(encPub)
	if err != nil {
		return nil, fmt.Errorf("mesh: the key a copy is sealed to: %w", err)
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("mesh: the key a copy is sealed to: %w", err)
	}

	return hpke.Seal(pk, hpke.HKDFSHA256(), hpke.AES256GCM(), info, plaintext)
}

func openSuccession(priv *ecdh.PrivateKey, info, sealed []byte) (SuccessionCopy, error) {
	k, err := hpke.NewDHKEMPrivateKey(priv)
	if err != nil {
		return SuccessionCopy{}, fmt.Errorf("mesh: the key of a copy: %w", err)
	}
	plaintext, err := hpke.Open(k, hpke.HKDFSHA256(), hpke.AES256GCM(), info, sealed)
	if err != nil {
		return SuccessionCopy{}, fmt.Errorf("mesh: the copy does not open: %w", err)
	}
	var copied SuccessionCopy
	if err := json.Unmarshal(plaintext, &copied); err != nil {
		// The cause is left out: it may quote the token it stumbled on.
		return SuccessionCopy{}, fmt.Errorf("mesh: the copy is not readable")
	}

	return copied, nil
}

// Succession fetches and opens this machine's copy.
func (c *Client) Succession(ctx context.Context) (SuccessionCopy, SuccessionResponse, error) {
	var out SuccessionResponse
	_, signer, err := c.ask(ctx, http.MethodGet, PathSuccession, nil, true, &out)
	if err != nil {
		return SuccessionCopy{}, out, err
	}
	out.Signer = signer
	copied, err := OpenSuccession(c.Keys.Enc, c.MemberID, out.Epoch, out.Sealed)

	return copied, out, err
}

// Offer gives the machine holding the baton the accounts this one renewed.
// offerKey is the key it takes them sealed to.
func (c *Client) Offer(ctx context.Context, offerKey []byte, copied SuccessionCopy) (int, error) {
	sealed, err := SealOffer(offerKey, c.MemberID, copied)
	if err != nil {
		return 0, err
	}
	body, err := json.Marshal(SuccessionOffer{Sealed: sealed})
	if err != nil {
		return 0, err
	}
	var out SuccessionTaken
	_, err = c.do(ctx, http.MethodPost, PathSuccession, body, true, &out)

	return out.Taken, err
}

// Probe asks c's own address whether the machine that signs with
// CoordinatorPub is behind it, and whether it holds the baton.
func (c *Client) Probe(ctx context.Context) (ProbeResponse, error) {
	var out ProbeResponse
	_, err := c.do(ctx, http.MethodGet, PathProbe, nil, false, &out)

	return out, err
}

// Handback asks the successor holding the baton to give it back, once this
// machine has the versions it names.
func (c *Client) Handback(ctx context.Context, versions map[string]uint64) error {
	body, err := json.Marshal(HandbackRequest{Versions: versions})
	if err != nil {
		return err
	}
	var out struct{}
	_, err = c.do(ctx, http.MethodPost, PathHandback, body, true, &out)

	return err
}

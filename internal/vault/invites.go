package vault

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Invite is a join the operator approved in advance
// (docs/TEAM-MEMBER-PROPOSAL.md §3): whoever proves, with ProofKey, that they
// opened the invite line becomes the member it names, receiving Accounts. It
// is consumed by the first valid proof and dropped at ExpiresAt.
type Invite struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Accounts []int  `json:"accounts"`
	// Person is whose machine it is for (persons.go); the member keeps it.
	Person string `json:"person,omitempty"`
	// ProofKey verifies the join's HMAC. It is derived from the spoken code
	// but opens no invite: the line's own key is a separate expansion.
	ProofKey []byte `json:"proofKey"`
	// Confirm keeps the operator's explicit approval: the join lands pending.
	Confirm   bool      `json:"confirm,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Access is what was made at the edge for this member; the member it
	// becomes keeps it, so a revocation can take it away again.
	Access AccessRef `json:"access,omitzero"`
}

// AccessRef names the Cloudflare Access objects made for one member: its
// service token and the policy admitting it. Ids only -- the token's secret
// exists in the invite line and on the member, never here.
type AccessRef struct {
	TokenID   string     `json:"tokenId,omitempty"`
	PolicyID  string     `json:"policyId,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// MaxInvites caps invites waiting at once.
const MaxInvites = 20

// ErrInviteRefused is the one answer to every invited join that does not go
// through: unknown, expired, already used, or a proof that does not verify.
// Telling them apart would tell a prober which invites exist.
var ErrInviteRefused = errors.New("vault: the invite is not valid: it expired, was already used, or the code was wrong")

// NewInviteID draws an invite's id. The caller draws it because the id goes
// inside the sealed invite line, and the proof key AddInvite stores comes out
// of sealing that line.
func NewInviteID() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("vault: generating an invite id: %w", err)
	}

	return hex.EncodeToString(raw), nil
}

// AddInvite records an invite for name, replacing an earlier one for the same
// name -- the operator lost the line, or sent it to the wrong place.
func (st *State) AddInvite(id, name string, accounts []int, proofKey []byte, confirm bool, now time.Time, valid time.Duration) (Invite, error) {
	st.ExpireInvites(now)
	if id == "" {
		return Invite{}, errors.New("vault: an invite needs an id")
	}
	if len(accounts) == 0 {
		return Invite{}, errors.New("vault: an invite names at least one account")
	}
	if err := st.checkAccounts(accounts); err != nil {
		return Invite{}, err
	}
	if len(proofKey) != 32 {
		return Invite{}, errors.New("vault: an invite's proof key is 32 bytes")
	}
	if valid <= 0 {
		return Invite{}, errors.New("vault: an invite is valid for a positive time")
	}
	if st.approvedByName(name) {
		return Invite{}, ErrNameTaken
	}
	st.Invites = slices.DeleteFunc(st.Invites, func(i Invite) bool { return i.Name == name })
	if len(st.Invites) >= MaxInvites {
		return Invite{}, fmt.Errorf("vault: %d invites are already waiting; revoke one first", MaxInvites)
	}
	inv := Invite{
		ID: id, Name: name, Accounts: slices.Clone(accounts), ProofKey: slices.Clone(proofKey),
		Confirm: confirm, CreatedAt: now.UTC(), ExpiresAt: now.Add(valid).UTC(),
	}
	st.Invites = append(st.Invites, inv)

	return inv, nil
}

// ExpireInvites drops invites past their time.
func (st *State) ExpireInvites(now time.Time) {
	st.Invites = slices.DeleteFunc(st.Invites, func(i Invite) bool { return !now.Before(i.ExpiresAt) })
}

// RevokeInvite drops the invite for name and answers it, if there was one.
func (st *State) RevokeInvite(name string) (Invite, bool) {
	at := slices.IndexFunc(st.Invites, func(i Invite) bool { return i.Name == name })
	if at < 0 {
		return Invite{}, false
	}
	gone := st.Invites[at]
	st.Invites = slices.Delete(st.Invites, at, at+1)

	return gone, true
}

// SetInviteAccess records what was made at the edge for invite id.
func (st *State) SetInviteAccess(id string, ref AccessRef) {
	for i := range st.Invites {
		if st.Invites[i].ID == id {
			st.Invites[i].Access = ref
		}
	}
}

// RedeemInvite turns invite id into a member with the given keys, when
// verify accepts the invite's proof key. The member is approved with the
// invite's accounts, or pending under Confirm; either way the invite is gone.
func (st *State) RedeemInvite(id string, verify func(proofKey []byte) bool, code string, signPub, encPub []byte, now time.Time) (Member, error) {
	st.ExpireInvites(now)
	at := slices.IndexFunc(st.Invites, func(i Invite) bool { return i.ID == id })
	if at < 0 || !verify(st.Invites[at].ProofKey) {
		return Member{}, ErrInviteRefused
	}
	inv := st.Invites[at]
	if st.approvedByName(inv.Name) {
		// Approved by hand while the invite waited.
		return Member{}, ErrInviteRefused
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return Member{}, fmt.Errorf("vault: generating a member id: %w", err)
	}
	m := Member{
		ID: hex.EncodeToString(raw), Name: inv.Name, Code: code, SignPub: signPub, EncPub: encPub,
		Accounts: slices.Clone(inv.Accounts), RequestedAt: now.UTC(), Pending: inv.Confirm,
		Person: inv.Person, Access: inv.Access,
	}
	if !inv.Confirm {
		approved := now.UTC()
		m.ApprovedAt = &approved
	}
	st.Invites = slices.Delete(st.Invites, at, at+1)
	// A join request under the same name, made the old way and never
	// approved, would make the name ambiguous to `team approve`.
	st.Members = slices.DeleteFunc(st.Members, func(x Member) bool { return x.Pending && x.Name == inv.Name })
	st.Members = append(st.Members, m)

	return m, nil
}

// EnsureCoordinatorKey answers this coordinator's signing key, creating it on
// first use. Members that joined by invite pinned its public half, so it is
// made once and never rotated silently: it travels in a backup.
func (st *State) EnsureCoordinatorKey() (ed25519.PrivateKey, error) {
	if len(st.CoordinatorKey) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(st.CoordinatorKey), nil
	}
	if len(st.CoordinatorKey) != 0 {
		return nil, errors.New("vault: the coordinator key has the wrong length; restore the vault from a backup")
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("vault: generating the coordinator key: %w", err)
	}
	st.CoordinatorKey = key.Seed()

	return key, nil
}

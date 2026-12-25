package vault

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Member is a machine allowed to receive badges from this coordinator
// (docs/TEAM-COORDINATOR-PROPOSAL.md). Only public keys are kept: the private
// halves never leave the member. A pending member asked to join and waits for
// the operator to compare its code and approve it.
type Member struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	SignPub  []byte `json:"signPub"`
	EncPub   []byte `json:"encPub"`
	Pending  bool   `json:"pending,omitempty"`
	Accounts []int  `json:"accounts,omitempty"`
	// Successor are the accounts whose refresh token this member holds a copy
	// of, to renew them while the coordinator is away (successors.go), and
	// LastCopyAt when it last fetched that copy.
	Successor   []int      `json:"successor,omitempty"`
	LastCopyAt  *time.Time `json:"lastCopyAt,omitempty"`
	RequestedAt time.Time  `json:"requestedAt"`
	ApprovedAt  *time.Time `json:"approvedAt,omitempty"`
	LastSeenAt  *time.Time `json:"lastSeenAt,omitempty"`
	// Person is whose machine this is (persons.go); empty for a member that
	// is its own person.
	Person string `json:"person,omitempty"`
	// Access is what `team invite` made at the edge for this member, when it
	// did (invites.go).
	Access AccessRef `json:"access,omitzero"`
}

// PendingFor is how long a join request waits for the operator. Short,
// because the pairing code is only 30 bits: what makes it enough is that a
// request does not linger.
const PendingFor = 15 * time.Minute

// MaxPending caps join requests waiting at once, so a flood of them cannot
// grow the vault or bury a real one.
const MaxPending = 5

// ErrTooManyPending reports a join refused because MaxPending are waiting.
var ErrTooManyPending = errors.New("vault: too many join requests are waiting for the operator")

// ErrNameTaken reports a join under the name of an approved member.
var ErrNameTaken = errors.New("vault: an approved member already has that name")

// ErrNoSuchMember reports a name, id or code that matches no member.
var ErrNoSuchMember = errors.New("vault: no member matches")

// RequestJoin records a pending member and returns it with a fresh id.
func (st *State) RequestJoin(name, code string, signPub, encPub []byte, now time.Time) (Member, error) {
	st.ExpirePending(now)
	pending := 0
	for _, m := range st.Members {
		if m.Pending {
			pending++
		} else if m.Name == name {
			return Member{}, ErrNameTaken
		}
	}
	if pending >= MaxPending {
		return Member{}, ErrTooManyPending
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return Member{}, fmt.Errorf("vault: generating a member id: %w", err)
	}
	m := Member{
		ID: hex.EncodeToString(raw), Name: name, Code: code,
		SignPub: signPub, EncPub: encPub, Pending: true, RequestedAt: now.UTC(),
	}
	st.Members = append(st.Members, m)

	return m, nil
}

// ExpirePending drops join requests older than PendingFor.
func (st *State) ExpirePending(now time.Time) {
	st.Members = slices.DeleteFunc(st.Members, func(m Member) bool {
		return m.Pending && now.Sub(m.RequestedAt) > PendingFor
	})
}

// FindMember returns the member with id, pending or not.
func (st *State) FindMember(id string) *Member {
	for i := range st.Members {
		if st.Members[i].ID == id {
			return &st.Members[i]
		}
	}

	return nil
}

// Approve lets the pending member with code in, receiving accounts. The code
// is matched exactly; two pending requests with one code is refused rather
// than guessed between.
func (st *State) Approve(code string, accounts []int, now time.Time) (*Member, error) {
	st.ExpirePending(now)
	var found *Member
	for i := range st.Members {
		m := &st.Members[i]
		if !m.Pending || m.Code != code {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("vault: two join requests carry code %s; revoke both and ask again", code)
		}
		found = m
	}
	if found == nil {
		return nil, fmt.Errorf("%w: no pending request with code %s (it may have expired after %s)", ErrNoSuchMember, code, PendingFor)
	}
	if len(accounts) == 0 {
		// A join that redeemed an invite remembers the invite's accounts.
		accounts = found.Accounts
	}
	if len(accounts) == 0 {
		return nil, errors.New("vault: approving a member needs the accounts it receives")
	}
	if err := st.checkAccounts(accounts); err != nil {
		return nil, err
	}
	for _, m := range st.Members {
		if !m.Pending && m.Name == found.Name {
			return nil, ErrNameTaken
		}
	}
	at := now.UTC()
	found.Pending = false
	found.ApprovedAt = &at
	found.Accounts = slices.Clone(accounts)

	return found, nil
}

// Assign replaces the accounts an approved member receives.
func (st *State) Assign(ref string, accounts []int) (*Member, error) {
	m, err := st.ResolveMember(ref)
	if err != nil {
		return nil, err
	}
	if m.Pending {
		return nil, fmt.Errorf("vault: member %s is still pending; approve it first", m.Name)
	}
	if err := st.checkAccounts(accounts); err != nil {
		return nil, err
	}
	for _, n := range m.Successor {
		if !slices.Contains(accounts, n) {
			return nil, fmt.Errorf("%w: %s, account %d", ErrHoldsCopy, m.Name, n)
		}
	}
	m.Accounts = slices.Clone(accounts)

	return m, nil
}

// Revoke removes the member ref names -- by name, id or pending code -- and
// returns what it was.
func (st *State) Revoke(ref string) (Member, error) {
	m, err := st.ResolveMember(ref)
	if err != nil {
		return Member{}, err
	}
	gone := *m
	st.Members = slices.DeleteFunc(st.Members, func(x Member) bool { return x.ID == gone.ID })

	return gone, nil
}

// ResolveMember finds a member by name, id or code.
func (st *State) ResolveMember(ref string) (*Member, error) {
	var found *Member
	for i := range st.Members {
		m := &st.Members[i]
		if m.Name != ref && m.ID != ref && m.Code != ref {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("vault: %q matches more than one member; use its id", ref)
		}
		found = m
	}
	if found == nil {
		return nil, fmt.Errorf("%w: %q", ErrNoSuchMember, ref)
	}

	return found, nil
}

// AssignedAccounts is every account some approved member receives.
func (st *State) AssignedAccounts() []int {
	var all []int
	for _, m := range st.Members {
		if !m.Pending {
			all = append(all, m.Accounts...)
		}
	}
	slices.Sort(all)

	return slices.Compact(all)
}

func (st *State) checkAccounts(accounts []int) error {
	for _, n := range accounts {
		if _, err := st.Resolve(fmt.Sprint(n)); err != nil {
			return err
		}
	}

	return nil
}

// dropAccountFromMembers keeps member assignments pointing at slots that exist.
func (st *State) dropAccountFromMembers(number int) {
	for i := range st.Members {
		st.Members[i].Accounts = slices.DeleteFunc(st.Members[i].Accounts, func(n int) bool { return n == number })
		st.Members[i].Successor = slices.DeleteFunc(st.Members[i].Successor, func(n int) bool { return n == number })
	}
}

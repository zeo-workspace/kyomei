package vault

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A successor is a member that holds a copy of some accounts' refresh tokens
// and renews them while the coordinator is away (docs/TEAM-MEMBER-PROPOSAL.md
// §10). A refresh token is single-use, so two machines that both think theirs
// is current can lose the account. What keeps that from happening is a version
// per account, kept by the arbiter: whoever holds the baton announces a renewal
// before making it, and a copy below the announced version is never used.

// CopyState is one vault's copy of an account that others hold too.
type CopyState struct {
	// Version is the renewal this token came from, as announced to the
	// arbiter. Zero before the first announcement.
	Version uint64 `json:"version,omitempty"`
	// Fresh is a login made here that was not announced yet: a token family of
	// its own, which replaces every copy.
	Fresh bool `json:"fresh,omitempty"`
	// Behind is the version another machine announced, when it is past this
	// one's: the token here may be spent, and is not used until the copy that
	// has that version arrives or somebody logs in again.
	Behind uint64 `json:"behind,omitempty"`
	// Restored is a login that came out of a backup and was not compared with
	// the arbiter's version yet. Any renewal announced since spent it, the ones
	// this very machine made included: the vault that kept their result is gone.
	Restored bool `json:"restored,omitempty"`
	// Ended: Version was announced with nobody named any more, so the login is
	// this vault's alone again. The version stays for the backups: without it
	// one taken from here on would look older than that announcement.
	Ended bool `json:"ended,omitempty"`
}

// Alone answers whether the login is this vault's and nobody else's: it never
// had a copy, or a renewal announced to the arbiter ended them all. That nobody
// is named any more is not enough.
func (c CopyState) Alone() bool { return c.Ended || c == CopyState{} }

// Open answers whether a copy of the login may still count somewhere else.
func (c CopyState) Open() bool { return !c.Alone() }

// IsBehind answers whether another machine renewed the account since this copy
// was made: its token may be spent, and its access token revoked.
func (c CopyState) IsBehind() bool { return !c.Fresh && c.Behind > c.Version }

// Standby is what a successor's vault keeps besides the accounts.
type Standby struct {
	// CopiedAt is when the coordinator last sent its copy.
	CopiedAt time.Time `json:"copiedAt"`
	// Delegation is the coordinator's word that this machine may answer for
	// it (mesh.Delegation), kept as it came.
	Delegation json.RawMessage `json:"delegation,omitempty"`
}

// ErrHoldsCopy reports a change that would leave a successor with a refresh
// token of an account it is no longer meant to have.
var ErrHoldsCopy = errors.New("vault: a successor holds a copy of the account's login; take it back first with `kyomei team successor NAME --remove`")

// ErrMayBeSpent reports a login that a successor renewed since, or one from a
// backup that was not compared with the arbiter yet.
var ErrMayBeSpent = errors.New("vault: the login here may be an old one, which nobody can renew: start kyomeid, which finds out and fetches the new one, or log in again with `kyomei add`")

// ErrCannotCopy reports an account no successor could renew.
var ErrCannotCopy = errors.New("vault: the account cannot be renewed by a successor")

// CopyID names the account to the arbiter and to the other machines, whose
// slot numbers may differ: a hash, so that the arbiter learns nothing. Empty
// when the account's id is not known.
func (a Account) CopyID() string {
	if a.AccountUUID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("kyomei-account-v1|" + a.AccountUUID))

	return hex.EncodeToString(sum[:8])
}

// Shared answers whether another machine holds a copy of account number.
func (st *State) Shared(number int) bool {
	return st.Standby != nil || len(st.copiedTo(number)) > 0
}

func (st *State) copiedTo(number int) []string {
	var names []string
	for _, m := range st.Members {
		if slices.Contains(m.Successor, number) {
			names = append(names, m.Name)
		}
	}

	return names
}

// epochSkip is how far LoseArbiter moves the epoch. The successors that stood
// in served under epochs this vault may not have heard of, and members refuse
// one below the highest they saw.
const epochSkip = 1 << 20

// LoseArbiter is LeaveArbiter with copies still open, by the operator's word:
// the arbiter that numbered them is gone for good.
func (st *State) LoseArbiter() {
	if st.HasSuccessors() || st.Standby != nil {
		return
	}
	st.Epoch += epochSkip
	st.LeaveArbiter()
}

// LeaveArbiter is for a vault that no longer has one: with no successor left
// either, the logins here are this vault's alone. One that another machine
// renewed stays unusable; a new login repairs it.
func (st *State) LeaveArbiter() {
	if st.HasSuccessors() || st.Standby != nil {
		return
	}
	st.Arbiter, st.ArbiterID = "", ""
	for i := range st.Accounts {
		if !st.Accounts[i].Copy.IsBehind() {
			st.Accounts[i].Copy = CopyState{}
		}
	}
}

// OpenCopies are the accounts whose copies somewhere else were not ended yet.
func (st *State) OpenCopies() []int {
	var open []int
	for _, a := range st.Accounts {
		if a.Copy.Open() && st.Arbiter != "" && !st.Shared(a.Number) {
			open = append(open, a.Number)
		}
	}

	return open
}

// CopyOfNewLogin is what a login just made here is to the copies of the
// account: a family of its own, which the arbiter has to hear of while a copy
// may still count. The version stays beside it: a backup taken before the
// arbiter heard is then not taken for an older login than it is.
func (st *State) CopyOfNewLogin(a Account) CopyState {
	if a.Copy.Ended && !st.Shared(a.Number) {
		return a.Copy
	}
	if !st.Shared(a.Number) && (a.Copy.Alone() || st.Arbiter == "") {
		return CopyState{}
	}

	return CopyState{Version: max(a.Copy.Version, a.Copy.Behind), Fresh: true}
}

// AwaitsLogin answers whether some login here is an old one, or came out of a
// backup and may be. A machine in this state takes nobody's copy away: what it
// knows of the successors may be as old as the login, and theirs the only one
// that works.
func (st *State) AwaitsLogin() bool {
	return slices.ContainsFunc(st.Accounts, func(a Account) bool { return a.Copy.IsBehind() || a.Copy.Restored })
}

// HasSuccessors answers whether any member holds a copy of an account.
func (st *State) HasSuccessors() bool {
	return slices.ContainsFunc(st.Members, func(m Member) bool { return len(m.Successor) > 0 })
}

// CheckNotShared refuses to let account number go while a successor has it:
// removed or exported here, it would go on being renewed there.
func (st *State) CheckNotShared(number int) error {
	if names := st.copiedTo(number); len(names) > 0 {
		return fmt.Errorf("%w (account %d, held by %s)", ErrHoldsCopy, number, strings.Join(names, ", "))
	}

	return nil
}

// CheckMayLeave refuses to hand account number's login to somebody who will
// renew it, while a successor has it too or the one here may be an old one.
func (st *State) CheckMayLeave(number int) error {
	if err := st.CheckNotShared(number); err != nil {
		return err
	}
	account, err := st.Resolve(fmt.Sprint(number))
	if err != nil {
		return err
	}
	if account.Copy.IsBehind() || (account.Copy.Restored && st.Arbiter != "") {
		return fmt.Errorf("%w (account %d)", ErrMayBeSpent, number)
	}

	return nil
}

// SetSuccessor makes ref the successor of accounts, which it must already
// receive; with none it stops being one. It answers the member, and the
// accounts it held a copy of and does not any more.
func (st *State) SetSuccessor(ref string, accounts []int) (*Member, []int, error) {
	m, err := st.ResolveMember(ref)
	if err != nil {
		return nil, nil, err
	}
	if m.Pending {
		return nil, nil, fmt.Errorf("vault: member %s is still pending; approve it first", m.Name)
	}
	accounts = slices.Compact(slices.Sorted(slices.Values(accounts)))
	for _, n := range accounts {
		account, err := st.Resolve(fmt.Sprint(n))
		if err != nil {
			return nil, nil, err
		}
		switch {
		case !slices.Contains(m.Accounts, n):
			return nil, nil, fmt.Errorf("vault: %s does not receive account %d; assign it first", m.Name, n)
		case account.LongLived, !account.HasRefreshToken():
			return nil, nil, fmt.Errorf("%w: account %d has no refresh token", ErrCannotCopy, n)
		case account.AccountUUID == "":
			return nil, nil, fmt.Errorf("%w: account %d has no account id; log in to it again", ErrCannotCopy, n)
		case account.ExportedAt != nil:
			return nil, nil, fmt.Errorf("account %d: %w", n, ErrExported)
		}
		if account.Copy.Alone() {
			// Nobody else has it until now, so this copy is the current one
			// whatever the arbiter remembers from before.
			account.Copy = CopyState{Version: account.Copy.Version, Fresh: true}
		}
	}
	dropped := slices.DeleteFunc(slices.Clone(m.Successor), func(n int) bool { return slices.Contains(accounts, n) })
	m.Successor = accounts
	if len(accounts) == 0 {
		m.Successor, m.LastCopyAt = nil, nil
	}

	return m, dropped, nil
}

// EnsureCopyKey returns the key other machines seal copies for this vault to,
// creating it on first use.
func (st *State) EnsureCopyKey() (*ecdh.PrivateKey, error) {
	if len(st.CopyKey) == 0 {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("vault: generating the key copies are sealed to: %w", err)
		}
		st.CopyKey = key.Bytes()
	}
	key, err := ecdh.X25519().NewPrivateKey(st.CopyKey)
	if err != nil {
		return nil, fmt.Errorf("vault: reading the key copies are sealed to: %w", err)
	}

	return key, nil
}

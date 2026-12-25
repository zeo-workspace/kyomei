package coordinator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// The gate in front of every renewal of an account that a successor holds a
// copy of (docs/TEAM-MEMBER-PROPOSAL.md §10.7). Every process of a machine
// goes through it -- kyomeid, the redelivery timer, a command typed by hand --
// because each of them can use a refresh token.
//
// Two things must hold. This machine has the baton, with enough of its lease
// left for a renewal to land. And the arbiter heard of the renewal first: a
// lease alone does not cover a machine that is suspended between checking it
// and using the token, and wakes when somebody else holds the baton. After the
// announcement no other copy is used, whenever the renewal lands.

// renewalMargin is the time a renewal started now may take to land.
const renewalMargin = 30 * time.Second

// ErrNoBaton reports a renewal of a shared account by a machine that does not
// hold the baton.
var ErrNoBaton = errors.New("coordinator: a successor may be renewing it: this machine renews it again once its kyomeid holds the renewal baton")

// errNotCompared reports a login out of a backup: only the arbiter's version
// says whether it was spent since (Server.compareVersion).
var errNotCompared = errors.New("coordinator: the login came out of a backup and may be an old one: this machine renews it once its kyomeid compared it with the arbiter")

// RenewalGate is refresh.Renewal.Gate for a vault with shared accounts. It lets
// every other account through without asking anybody.
type RenewalGate struct {
	// Holder answers what this machine calls itself in its vault's lease.
	Holder func() (string, error)
	// Dial answers the arbiter at url, with this machine's key.
	Dial func(url string) (*ArbiterBaton, error)
	Now  func() time.Time
}

// Allow implements refresh.Renewal.Gate.
func (g *RenewalGate) Allow(ctx context.Context, st *vault.State, account *vault.Account) error {
	if account.Copy.IsBehind() {
		return &BehindError{Version: account.Copy.Behind}
	}
	shared := st.Shared(account.Number)
	if !shared && account.Copy.Alone() {
		return nil
	}
	if !shared && st.Arbiter == "" {
		account.Copy = vault.CopyState{}

		return nil
	}
	if account.Copy.Restored {
		return errNotCompared
	}
	holder, err := g.Holder()
	if err != nil {
		return err
	}
	if !HoldsBaton(st, holder, g.Now()) {
		return ErrNoBaton
	}
	version, err := g.announce(ctx, st, account)
	var behind *BehindError
	if errors.As(err, &behind) {
		account.Copy.Fresh, account.Copy.Behind = false, behind.Version
	}
	if err != nil {
		return err
	}
	// With the last successor gone, the announcement just made ends its copy:
	// from here on, and not before, the account is this vault's alone.
	account.Copy = vault.CopyState{Version: version, Ended: !shared}

	return nil
}

// HoldsBaton answers whether holder's kyomeid has the baton, by the lease it
// keeps in this vault, for long enough that a renewal can land.
func HoldsBaton(st *vault.State, holder string, now time.Time) bool {
	return st.Baton != nil && st.Baton.Holder == holder && now.Before(st.Baton.ExpiresAt.Add(-renewalMargin))
}

func (g *RenewalGate) announce(ctx context.Context, st *vault.State, account *vault.Account) (uint64, error) {
	if st.Arbiter == "" {
		return 0, errors.New("coordinator: a successor holds a copy of the account and no arbiter is recorded; start kyomeid with --arbiter")
	}
	id := account.CopyID()
	if id == "" {
		return 0, fmt.Errorf("%w: account %d has no account id", vault.ErrCannotCopy, account.Number)
	}
	arbiter, err := g.Dial(st.Arbiter)
	if err != nil {
		return 0, err
	}

	return arbiter.Announce(ctx, st.Baton.Epoch, id, account.Copy)
}

// MachineGate is the gate for the vault this machine's kyomeid serves. Neither
// the instance id nor the arbiter key is read before an account that somebody
// holds a copy of needs a renewal.
func MachineGate(paths platform.Paths, now func() time.Time) *RenewalGate {
	return &RenewalGate{
		Holder: func() (string, error) { return platform.InstanceID(paths.InstanceFile) },
		Dial:   func(url string) (*ArbiterBaton, error) { return MachineArbiter(paths, url) },
		Now:    now,
	}
}

// MachineArbiter is the arbiter at url as this machine's kyomeid asks it.
func MachineArbiter(paths platform.Paths, url string) (*ArbiterBaton, error) {
	if _, err := mesh.NewClient(url); err != nil {
		return nil, fmt.Errorf("the arbiter's address %s: %w", url, err)
	}
	key, err := platform.ArbiterKey(paths.ArbiterKeyFile)
	if err != nil {
		return nil, err
	}

	return &ArbiterBaton{URL: url, Key: key, Client: &http.Client{Timeout: 10 * time.Second}}, nil
}

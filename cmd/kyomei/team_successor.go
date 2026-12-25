package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// team successor (docs/TEAM-MEMBER-PROPOSAL.md §10.7): which member may renew
// which accounts while this machine is away. It sends refresh tokens to another
// machine, so it asks first.

func (a *app) teamSuccessor(ctx context.Context, args []string) error {
	name, rest := splitRef(args)
	flags := newFlags("team successor")
	refs := flags.String("accounts", "", "the accounts whose login this member keeps a copy of, comma-separated")
	remove := flags.Bool("remove", false, "take the copies back and renew the accounts")
	force := flags.Bool("force", false, "with --remove: go on although the arbiter does not answer")
	yes := flags.Bool("yes", false, "do not ask")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	everyone := name == "" && *remove && *force
	if (name == "" && !everyone) || (*refs == "") == !*remove || (*force && !*remove) {
		return usageError{"team successor needs NAME and --accounts REF[,REF], or NAME --remove, or [NAME] --remove --force"}
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	if *remove {
		return a.removeSuccessors(ctx, state, name, *force)
	}
	if state.Arbiter == "" {
		return errors.New("a successor needs an arbiter, which says which of the two machines may renew: deploy arbiter/, then run `kyomeid serve --arbiter URL --tunnel-url URL` here once (docs/TEAM-MEMBER-PROPOSAL.md §10.7)")
	}
	numbers, err := resolveRefs(state, *refs)
	if err != nil {
		return err
	}
	// Tried on this copy of the vault first: nothing is asked for in vain.
	member, _, err := state.SetSuccessor(name, numbers)
	if err != nil {
		return err
	}
	if !*yes {
		terminal, err := a.terminal()
		if err != nil {
			return fmt.Errorf("no terminal to ask on; --yes goes on without asking: %w", err)
		}
		defer func() { _ = terminal.Close() }()
		if err := askYes(ctx, terminal, successorQuestion(state, *member)); err != nil {
			fmt.Fprintln(a.stderr, "kyomei: nothing changed")

			return errNothingToDo
		}
	}

	return a.changeSuccessor(ctx, member.Name, member.Successor, false)
}

func successorQuestion(st *vault.State, m vault.Member) string {
	var names []string
	for _, n := range m.Successor {
		if account, err := st.Resolve(fmt.Sprint(n)); err == nil {
			names = append(names, fmt.Sprintf("  %d  %s\n", n, orDash(account.Email)))
		}
	}

	return fmt.Sprintf("%s will keep a copy of the full login of:\n%sWith it that machine can use these accounts without you, for as long as you leave it there.\n"+
		"Do this only for a machine you trust as much as this one. Go on? [y/N] ", m.Name, strings.Join(names, ""))
}

// removeSuccessors takes the copies back from name; with force and no name,
// from everybody. force is for an arbiter that is gone for good: it also
// settles what a successor removed earlier may still have, which kyomeid ends
// by itself while there is an arbiter.
func (a *app) removeSuccessors(ctx context.Context, state *vault.State, name string, force bool) error {
	var names []string
	for _, m := range state.Members {
		if name == "" && len(m.Successor) > 0 {
			names = append(names, m.Name)
		}
	}
	if name != "" {
		member, err := state.ResolveMember(name)
		if err != nil {
			return err
		}
		if len(member.Successor) > 0 {
			names = []string{member.Name}
		} else if !force {
			fmt.Fprintf(a.stderr, "kyomei: %s holds no copy of any login\n", member.Name)

			return errNothingToDo
		}
	}
	var errs []error
	for _, n := range names {
		errs = append(errs, a.changeSuccessor(ctx, n, nil, force))
	}
	if !force {
		return errors.Join(errs...)
	}
	settled, err := a.settleOpenCopies(ctx)
	if !settled && len(names) == 0 && err == nil {
		fmt.Fprintln(a.stderr, "kyomei: no copy of any login is out")

		return errNothingToDo
	}

	return errors.Join(append(errs, err)...)
}

// settleOpenCopies ends, without the arbiter, the copies of successors that
// are none any more. It answers whether there was one.
func (a *app) settleOpenCopies(ctx context.Context) (bool, error) {
	state, err := a.store.Read()
	if err != nil {
		return false, err
	}
	open := state.OpenCopies()
	if len(open) == 0 || state.HasSuccessors() {
		return false, nil
	}
	if _, err := a.arbiterRoster(ctx, state); err == nil || errors.Is(err, coordinator.ErrArbiterRefused) {
		return true, errors.Join(err, fmt.Errorf("a former successor may still have a login of account(s) %v, and the arbiter answers: start kyomeid with --arbiter, which ends those copies by itself", open))
	}
	if err := a.store.Update(ctx, func(st *vault.State) error {
		st.LoseArbiter()

		return nil
	}); err != nil {
		return true, err
	}

	return true, a.endCopies(ctx, "the former successor", open)
}

// changeSuccessor makes accounts what name holds copies of. What it held and no
// longer does is renewed here, which ends its copy: the arbiter is told first,
// so that name cannot renew an account while this machine does.
func (a *app) changeSuccessor(ctx context.Context, name string, accounts []int, force bool) error {
	dropped, err := a.dropCopies(ctx, name, accounts, dropping{withoutArbiter: force, givingUp: force})
	if err != nil {
		return err
	}
	if len(accounts) > 0 {
		fmt.Fprintf(a.stderr, "kyomei: %s may stand in for this machine with accounts %v; there, run `kyomei standby --tunnel-url URL`\n", name, accounts)
	}
	if len(dropped) == 0 {
		return nil
	}
	if len(accounts) == 0 {
		fmt.Fprintf(a.stderr, "kyomei: %s may not stand in for this machine any more\n", name)
	}

	return a.endCopies(ctx, name, dropped)
}

// dropping is how far taking a copy back may go.
type dropping struct {
	// withoutArbiter: go on although the arbiter does not answer.
	withoutArbiter bool
	// givingUp: go on although the successor renewed after this machine last
	// did, so that its login is the only one that works.
	givingUp bool
}

// dropCopies records that ref holds copies of accounts and of nothing else,
// at the arbiter and in the vault, and answers what it held besides. In the
// vault each of those stays open (vault.CopyState.Open): only a renewal that
// the arbiter heard of ends a copy.
func (a *app) dropCopies(ctx context.Context, ref string, accounts []int, how dropping) ([]int, error) {
	state, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	before, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	member, going, err := state.SetSuccessor(ref, accounts)
	if err != nil {
		return nil, err
	}
	name := member.Name
	// Asked on both sides of the naming: the one that is about to lose its
	// place may be renewing right now.
	newer, unheard := a.renewedElsewhere(ctx, state, going)
	if len(newer) > 0 && !how.givingUp {
		return nil, a.keepsLogin(name, newer)
	}
	if unheard == nil {
		unheard = a.nameSuccessors(ctx, state)
	}
	if errors.Is(unheard, coordinator.ErrArbiterRefused) {
		return nil, fmt.Errorf("the arbiter answers and does not take this machine's word, so it is not gone; nothing changed: %w", unheard)
	}
	if unheard != nil {
		if len(going) > 0 && !how.withoutArbiter {
			return nil, fmt.Errorf("the arbiter was not told, so %s could still stand in; nothing changed. If the arbiter is gone for good, run `kyomei team successor %s --remove --force`: %w", name, name, unheard)
		}
		a.log.WarnContext(ctx, "the arbiter was not told who the successors are; kyomeid tells it at its next check", slog.String("error", unheard.Error()))
	} else if newer, unheard = a.renewedElsewhere(ctx, state, going); len(newer) > 0 && !how.givingUp {
		return nil, errors.Join(a.keepsLogin(name, newer), a.nameSuccessors(ctx, before))
	}

	var dropped []int
	err = a.store.Update(ctx, func(st *vault.State) error {
		member, gone, err := st.SetSuccessor(ref, accounts)
		if err != nil {
			return err
		}
		dropped = gone
		for i := range st.Accounts {
			account := &st.Accounts[i]
			if version := newer[account.Number]; version > account.Copy.Version && !account.Copy.Fresh {
				account.Copy.Behind = version
			}
		}
		if unheard != nil && how.withoutArbiter {
			st.LoseArbiter()
		}
		a.keyring.Events.Emit(ctx, observability.EventSuccession, slog.String("outcome", "named"),
			slog.String("member", member.Name), coordinator.AccountsAttr(member.Successor))

		return nil
	})

	return dropped, err
}

// renewedElsewhere answers which of accounts were renewed after the login here,
// and to what version. The error says that the arbiter did not answer, or that
// it is not the one that knows.
func (a *app) renewedElsewhere(ctx context.Context, st *vault.State, accounts []int) (map[int]uint64, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	roster, err := a.arbiterRoster(ctx, st)
	newer := map[int]uint64{}
	for _, n := range accounts {
		account, missing := st.Resolve(fmt.Sprint(n))
		if missing != nil || account.Copy.Fresh {
			continue
		}
		if account.Copy.IsBehind() {
			newer[n] = account.Copy.Behind
		}
		for _, v := range roster.Versions {
			// This machine's own announcement counts too against a login out of
			// a backup: the vault that kept its result is gone.
			if v.Account == account.CopyID() && (!v.Mine || account.Copy.Restored) && v.Version > max(account.Copy.Version, newer[n]) {
				newer[n] = v.Version
			}
		}
	}

	return newer, err
}

func (a *app) keepsLogin(name string, newer map[int]uint64) error {
	return fmt.Errorf("a successor renewed account(s) %v after this machine did, so the only login that works is there; nothing changed. Start kyomeid here with %s online: it takes the login back. "+
		"To give that login up and log in again here, run `kyomei team successor %s --remove --force`", slices.Sorted(maps.Keys(newer)), name, name)
}

func (a *app) arbiterRoster(ctx context.Context, st *vault.State) (coordinator.Roster, error) {
	if st.Arbiter == "" {
		return coordinator.Roster{}, errors.New("no arbiter is recorded in this vault")
	}
	arbiter, err := coordinator.MachineArbiter(a.paths, st.Arbiter)
	if err != nil {
		return coordinator.Roster{}, err
	}

	roster, err := arbiter.Roster(ctx)
	if err == nil && st.ArbiterID != "" && st.ArbiterID != roster.Arbiter {
		return coordinator.Roster{}, coordinator.ErrOtherArbiter
	}

	return roster, err
}

func (a *app) nameSuccessors(ctx context.Context, st *vault.State) error {
	if st.Arbiter == "" {
		return errors.New("no arbiter is recorded in this vault")
	}
	arbiter, err := coordinator.MachineArbiter(a.paths, st.Arbiter)
	if err != nil {
		return err
	}

	return arbiter.SetSuccessors(ctx, coordinator.NamedSuccessors(st))
}

// endCopies renews accounts once: a refresh token is single-use, so the copy
// name still has is spent.
func (a *app) endCopies(ctx context.Context, name string, accounts []int) error {
	var alive, spent []string
	for _, n := range accounts {
		_, err := a.keyring.Renewal.EnsureFresh(ctx, fmt.Sprint(n), 24*time.Hour)
		switch {
		case errors.Is(err, refresh.ErrQuarantined), errors.Is(err, refresh.ErrCopyBehind):
			spent = append(spent, fmt.Sprint(n))
		case err != nil:
			alive = append(alive, fmt.Sprintf("account %d (%v)", n, err))
		}
	}
	_, redeliverErr := a.keyring.Redeliver(ctx)
	if len(alive) == 0 && len(spent) == 0 {
		fmt.Fprintf(a.stderr, "kyomei: accounts %v renewed; the copies %s has are spent\n", accounts, name)

		return redeliverErr
	}
	var says []string
	if len(alive) > 0 {
		says = append(says, fmt.Sprintf("%s still has a working login of %s: kyomeid renews it, which ends that login, at its next check with the renewal baton; or run `kyomei renew REF` once that is solved", name, strings.Join(alive, "; ")))
	}
	if len(spent) > 0 {
		// It renewed them after this machine last did: its login is the live one.
		says = append(says, fmt.Sprintf("%s has the only working login of account(s) %s: log in again with `kyomei add`, and end the old sessions in the account's settings on claude.ai, because no renewal here reaches that login",
			name, strings.Join(spent, ", ")))
	}

	return errors.Join(errors.New(strings.Join(says, "\n")), redeliverErr)
}

func successorNote(v memberView, now time.Time) string {
	if len(v.Successor) == 0 {
		return ""
	}
	last := "never fetched"
	if v.LastCopyAt != nil {
		last = "copied " + now.Sub(*v.LastCopyAt).Round(time.Second).String() + " ago"
	}

	return fmt.Sprintf("\tsuccessor for %v, %s", v.Successor, last)
}

// revokedSuccessors takes the copies back from the members about to be
// revoked -- name's, or all of whose machines -- while they are still in the
// vault. It answers who held what.
func (a *app) revokedSuccessors(ctx context.Context, name, whose string, keepBadges bool) (map[string][]int, error) {
	state, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	held := map[string][]int{}
	for _, m := range state.Members {
		revoked := name != "" && slices.Contains([]string{m.Name, m.ID, m.Code}, name)
		if whose != "" {
			revoked = m.PersonName() == whose
		}
		if !revoked || len(m.Successor) == 0 {
			continue
		}
		if keepBadges {
			return nil, fmt.Errorf("%s holds a copy of the login of accounts %v, which only renewing them ends: revoke it without --keep-badges", m.Name, m.Successor)
		}
		// A machine that is to go goes, whatever it renewed: endCopies says what
		// that costs.
		if held[m.Name], err = a.dropCopies(ctx, m.ID, nil, dropping{givingUp: true}); err != nil {
			return nil, err
		}
	}

	return held, nil
}

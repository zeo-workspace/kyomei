package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// teamRevoke removes a member, or with --person every machine and waiting
// invite of one person. Their next request is refused; a badge already held
// lives until it expires, unless its account is renewed -- a renewal revokes
// every earlier access token (measured 2026-11-28). The other members on those
// accounts re-pull through their /v1/wait.
func (a *app) teamRevoke(ctx context.Context, args []string) error {
	name, rest := splitRef(args)
	flags := newFlags("team revoke")
	person := flags.String("person", "", "remove every machine and waiting invite of this person, instead of one NAME")
	keepBadges := flags.Bool("keep-badges", false, "do not renew the member's accounts: the badges it holds work until they expire")
	// 0.7.0's opt-in, now the default; still accepted so scripts keep working.
	_ = flags.Bool("rotate", false, "the default since 0.8.0")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	whose := strings.TrimSpace(*person)
	if (name == "") == (whose == "") {
		return usageError{"team revoke needs NAME, or --person PERSON, and not both"}
	}
	copies, err := a.revokedSuccessors(ctx, name, whose, *keepBadges)
	if err != nil {
		return err
	}
	var members []vault.Member
	var invites []vault.Invite
	if err := a.store.Update(ctx, func(st *vault.State) error {
		var err error
		if whose != "" {
			members, invites, err = st.RevokePerson(whose)

			return err
		}
		gone, err := st.Revoke(name)
		// The name may be an invite nobody used yet, a member, or both.
		if invite, invited := st.RevokeInvite(name); invited {
			invites = append(invites, invite)
			if errors.Is(err, vault.ErrNoSuchMember) {
				return nil
			}
		}
		if err != nil {
			return err
		}
		members = append(members, gone)

		return nil
	}); err != nil {
		return err
	}
	if err := a.keyring.Reports.Revoked(ctx, members, a.now()); err != nil {
		// Their sessions count for nothing anyway: ReportedSessions asks the
		// vault who is a member. Only `team usage` may name them as they were.
		a.log.WarnContext(ctx, "recording the revocation in the members' reports", slog.String("error", err.Error()))
	}
	a.revokedAccess(ctx, members, invites)
	rotate := !*keepBadges
	for _, m := range members {
		a.keyring.Events.Emit(ctx, observability.EventMemberRevoked, slog.String("member", m.Name), slog.Bool("rotate", rotate))
	}

	// What a successor held is a full login, not a badge: its accounts are
	// renewed by endCopies, which says what it means when one is not.
	for i, m := range members {
		members[i].Accounts = slices.DeleteFunc(slices.Clone(m.Accounts), func(n int) bool { return slices.Contains(copies[m.Name], n) })
	}
	err = a.endBadges(ctx, members, invites, rotate)
	for who, accounts := range copies {
		err = errors.Join(err, a.endCopies(ctx, who, accounts))
	}

	return err
}

// revokedAccess takes what each of them had at the edge away: once per name,
// since an invite and the member it was for share one.
func (a *app) revokedAccess(ctx context.Context, members []vault.Member, invites []vault.Invite) {
	var names []string
	refs := map[string][]vault.AccessRef{}
	add := func(name string, ref vault.AccessRef) {
		if _, seen := refs[name]; !seen {
			names = append(names, name)
		}
		refs[name] = append(refs[name], ref)
	}
	for _, m := range members {
		add(m.Name, m.Access)
	}
	for _, i := range invites {
		add(i.Name, i.Access)
	}
	for _, name := range names {
		a.removeAccess(ctx, name, refs[name]...)
	}
}

// endBadges says who is out and ends the badges they hold, by renewing each
// of their accounts once -- called when all of them are out, so none can pull
// the renewed badge. An account that cannot be renewed leaves its badge alive,
// and the operator has to know which.
func (a *app) endBadges(ctx context.Context, members []vault.Member, invites []vault.Invite, rotate bool) error {
	var names []string
	var accounts []int
	for _, m := range members {
		names = append(names, m.Name)
		if !m.Pending {
			accounts = append(accounts, m.Accounts...)
		}
	}
	for _, i := range invites {
		if len(members) == 0 || !slices.Contains(names, i.Name) {
			fmt.Fprintf(a.stderr, "kyomei: the invite for %s is revoked; the line already sent opens nothing here\n", i.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(accounts)
	accounts = slices.Compact(accounts)
	who := strings.Join(names, ", ")
	fmt.Fprintf(a.stderr, "kyomei: %s removed\n", who)
	if len(accounts) == 0 {
		return nil
	}
	if !rotate {
		fmt.Fprintf(a.stderr, "kyomei: the badge it holds works until it expires (--keep-badges)\n")

		return nil
	}
	var failed []string
	for _, number := range accounts {
		if _, err := a.keyring.Renewal.EnsureFresh(ctx, fmt.Sprint(number), 24*time.Hour); err != nil {
			failed = append(failed, fmt.Sprintf("account %d (%v)", number, err))
		}
	}
	_, redeliverErr := a.keyring.Redeliver(ctx)
	if len(failed) > 0 {
		return errors.Join(fmt.Errorf("removed: %s; but their badge works until it expires for: %s", who, strings.Join(failed, "; ")), redeliverErr)
	}
	fmt.Fprintf(a.stderr, "kyomei: accounts %v renewed; the badges %s held are dead\n", accounts, who)

	return redeliverErr
}

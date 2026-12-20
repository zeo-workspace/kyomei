package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// team manages the members of this coordinator. It works on the vault
// directly, so kyomeid need not be running; a running kyomeid sees each change
// on its next read.
func (a *app) team(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError{"team needs a subcommand: list, pending, invite, access, approve, assign, revoke"}
	}
	switch sub, rest := args[0], args[1:]; sub {
	case "list":
		return a.teamList(rest, false)
	case "pending":
		return a.teamList(rest, true)
	case "invite":
		return a.teamInvite(ctx, rest)
	case "access":
		return a.teamAccess(ctx, rest)
	case "approve":
		return a.teamApprove(ctx, rest)
	case "assign":
		return a.teamAssign(ctx, rest)
	case "revoke":
		return a.teamRevoke(ctx, rest)
	default:
		return usageError{fmt.Sprintf("unknown team subcommand %q", sub)}
	}
}

type memberView struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Code        string     `json:"code"`
	Status      string     `json:"status"`
	Accounts    []int      `json:"accounts"`
	RequestedAt time.Time  `json:"requestedAt"`
	ApprovedAt  *time.Time `json:"approvedAt,omitempty"`
	LastSeenAt  *time.Time `json:"lastSeenAt,omitempty"`
}

// inviteListView is an invite waiting to be used, as `team list` shows it:
// never its proof key, and the line and the code exist only at `team invite`.
type inviteListView struct {
	Name      string    `json:"name"`
	Accounts  []int     `json:"accounts"`
	ExpiresAt time.Time `json:"expiresAt"`
	Confirm   bool      `json:"confirm"`
}

func (a *app) teamList(args []string, onlyPending bool) error {
	flags := newFlags("team list")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	state.ExpirePending(a.now())
	views := []memberView{}
	for _, m := range state.Members {
		if onlyPending && !m.Pending {
			continue
		}
		status := "approved"
		if m.Pending {
			status = "pending"
		}
		accounts := m.Accounts
		if accounts == nil {
			accounts = []int{}
		}
		views = append(views, memberView{
			ID: m.ID, Name: m.Name, Code: m.Code, Status: status, Accounts: accounts,
			RequestedAt: m.RequestedAt, ApprovedAt: m.ApprovedAt, LastSeenAt: m.LastSeenAt,
		})
	}
	state.ExpireInvites(a.now())
	invites := []inviteListView{}
	for _, inv := range state.Invites {
		invites = append(invites, inviteListView{Name: inv.Name, Accounts: inv.Accounts, ExpiresAt: inv.ExpiresAt, Confirm: inv.Confirm})
	}
	shared := sharedAccounts(state, "", nil, a.now())
	if *asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int              `json:"schemaVersion"`
			Epoch         uint64           `json:"epoch"`
			Members       []memberView     `json:"members"`
			Invites       []inviteListView `json:"invites"`
			// SharedAccounts (0.11.0) are the accounts several machines take.
			SharedAccounts []sharedAccount `json:"sharedAccounts"`
		}{schemaVersion, state.Epoch, views, invites, shared})
	}
	if len(views) == 0 && len(invites) == 0 {
		return errNothingToDo
	}
	for _, inv := range invites {
		fmt.Fprintf(a.stdout, "%s\t-\tinvited\taccounts %v\texpires in %s\n", inv.Name, inv.Accounts, inv.ExpiresAt.Sub(a.now()).Round(time.Minute))
	}
	for _, v := range views {
		seen := "-"
		if v.LastSeenAt != nil {
			seen = a.now().Sub(*v.LastSeenAt).Round(time.Second).String() + " ago"
		}
		fmt.Fprintf(a.stdout, "%s\t%s\t%s\taccounts %v\tseen %s\n", v.Name, v.Code, v.Status, v.Accounts, seen)
	}
	if !onlyPending {
		warnShared(a.stderr, shared)
	}

	return nil
}

func (a *app) teamApprove(ctx context.Context, args []string) error {
	code, rest := splitRef(args)
	flags := newFlags("team approve")
	refs := flags.String("accounts", "", "the accounts this member receives, comma-separated (number, alias or e-mail)")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if code == "" {
		return usageError{"team approve needs CODE (and --accounts, unless an invite already named them)"}
	}
	var approved vault.Member
	var shared []sharedAccount
	err := a.store.Update(ctx, func(st *vault.State) error {
		var numbers []int
		if *refs != "" {
			var err error
			if numbers, err = resolveRefs(st, *refs); err != nil {
				return err
			}
		}
		m, err := st.Approve(strings.ToUpper(code), numbers, a.now())
		if err != nil {
			return err
		}
		approved = *m
		shared = sharedAccounts(st, m.Name, m.Accounts, a.now())

		return nil
	})
	if err != nil {
		return err
	}
	a.keyring.Events.Emit(ctx, observability.EventMemberApproved, slog.String("member", approved.Name), slog.String("accounts", fmt.Sprint(approved.Accounts)))
	fmt.Fprintf(a.stderr, "kyomei: %s is in, receiving accounts %v\n", approved.Name, approved.Accounts)
	warnShared(a.stderr, shared)
	fmt.Fprintln(a.stdout, approved.ID)

	return nil
}

func (a *app) teamAssign(ctx context.Context, args []string) error {
	name, rest := splitRef(args)
	flags := newFlags("team assign")
	refs := flags.String("accounts", "", "the accounts this member receives, comma-separated")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if name == "" || *refs == "" {
		return usageError{"team assign needs NAME and --accounts"}
	}
	var assigned vault.Member
	var shared []sharedAccount
	err := a.store.Update(ctx, func(st *vault.State) error {
		numbers, err := resolveRefs(st, *refs)
		if err != nil {
			return err
		}
		m, err := st.Assign(name, numbers)
		if err != nil {
			return err
		}
		assigned = *m
		shared = sharedAccounts(st, m.Name, m.Accounts, a.now())

		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "kyomei: %s now receives accounts %v\n", assigned.Name, assigned.Accounts)
	warnShared(a.stderr, shared)

	return nil
}

// teamRevoke removes a member. Its next request is refused; the badge it
// already holds lives until it expires, unless --rotate renews its accounts --
// a renewal revokes every earlier access token (measured 2026-11-28). The
// other members on those accounts re-pull through their /v1/wait.
func (a *app) teamRevoke(ctx context.Context, args []string) error {
	name, rest := splitRef(args)
	flags := newFlags("team revoke")
	keepBadges := flags.Bool("keep-badges", false, "do not renew the member's accounts: the badges it holds work until they expire")
	// 0.7.0's opt-in, now the default; still accepted so scripts keep working.
	_ = flags.Bool("rotate", false, "the default since 0.8.0")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if name == "" {
		return usageError{"team revoke needs NAME"}
	}
	var gone vault.Member
	var invite vault.Invite
	inviteOnly := false
	if err := a.store.Update(ctx, func(st *vault.State) error {
		var err error
		gone, err = st.Revoke(name)
		// The name may be an invite nobody used yet, a member, or both.
		var invited bool
		invite, invited = st.RevokeInvite(name)
		if errors.Is(err, vault.ErrNoSuchMember) && invited {
			inviteOnly = true

			return nil
		}

		return err
	}); err != nil {
		return err
	}
	a.removeAccess(ctx, name, gone.Access, invite.Access)
	if inviteOnly {
		fmt.Fprintf(a.stderr, "kyomei: the invite for %s is revoked; the line already sent opens nothing here\n", name)

		return nil
	}
	rotate := !*keepBadges
	a.keyring.Events.Emit(ctx, observability.EventMemberRevoked, slog.String("member", gone.Name), slog.Bool("rotate", rotate))
	fmt.Fprintf(a.stderr, "kyomei: %s removed\n", gone.Name)
	if !rotate || gone.Pending || len(gone.Accounts) == 0 {
		if len(gone.Accounts) > 0 && !gone.Pending {
			fmt.Fprintf(a.stderr, "kyomei: the badge it holds works until it expires (--keep-badges)\n")
		}

		return nil
	}
	// A renewal revokes every access token handed out before it: that is
	// what ends the badges the member holds. An account that cannot be
	// renewed leaves its badge alive, and the operator has to know which.
	var failed []string
	for _, number := range gone.Accounts {
		if _, err := a.keyring.Renewal.EnsureFresh(ctx, fmt.Sprint(number), 24*time.Hour); err != nil {
			failed = append(failed, fmt.Sprintf("account %d (%v)", number, err))
		}
	}
	_, redeliverErr := a.keyring.Redeliver(ctx)
	if len(failed) > 0 {
		return errors.Join(fmt.Errorf("%s is removed, but its badge works until it expires for: %s", gone.Name, strings.Join(failed, "; ")), redeliverErr)
	}
	fmt.Fprintf(a.stderr, "kyomei: accounts %v renewed; the badges %s held are dead\n", gone.Accounts, gone.Name)

	return redeliverErr
}

func resolveRefs(st *vault.State, list string) ([]int, error) {
	var numbers []int
	for ref := range strings.SplitSeq(list, ",") {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		account, err := st.Resolve(ref)
		if err != nil {
			return nil, err
		}
		numbers = append(numbers, account.Number)
	}

	return numbers, nil
}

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
		return usageError{"team needs a subcommand: list, pending, invite, approve, assign, revoke"}
	}
	switch sub, rest := args[0], args[1:]; sub {
	case "list":
		return a.teamList(rest, false)
	case "pending":
		return a.teamList(rest, true)
	case "invite":
		return a.teamInvite(ctx, rest)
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
	if *asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int              `json:"schemaVersion"`
			Epoch         uint64           `json:"epoch"`
			Members       []memberView     `json:"members"`
			Invites       []inviteListView `json:"invites"`
		}{schemaVersion, state.Epoch, views, invites})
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

		return nil
	})
	if err != nil {
		return err
	}
	a.keyring.Events.Emit(ctx, observability.EventMemberApproved, slog.String("member", approved.Name), slog.String("accounts", fmt.Sprint(approved.Accounts)))
	fmt.Fprintf(a.stderr, "kyomei: %s is in, receiving accounts %v\n", approved.Name, approved.Accounts)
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

		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "kyomei: %s now receives accounts %v\n", assigned.Name, assigned.Accounts)

	return nil
}

// teamRevoke removes a member. Its next request is refused; the badge it
// already holds lives until it expires, unless --rotate renews its accounts --
// a renewal revokes every earlier access token (measured 2026-11-28). The
// other members on those accounts re-pull through their /v1/wait.
func (a *app) teamRevoke(ctx context.Context, args []string) error {
	name, rest := splitRef(args)
	flags := newFlags("team revoke")
	rotate := flags.Bool("rotate", false, "also renew the member's accounts, killing the badges it holds now")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if name == "" {
		return usageError{"team revoke needs NAME"}
	}
	var gone vault.Member
	inviteOnly := false
	if err := a.store.Update(ctx, func(st *vault.State) error {
		var err error
		gone, err = st.Revoke(name)
		// The name may be an invite nobody used yet, a member, or both.
		invited := st.RevokeInvite(name)
		if errors.Is(err, vault.ErrNoSuchMember) && invited {
			inviteOnly = true

			return nil
		}

		return err
	}); err != nil {
		return err
	}
	if inviteOnly {
		fmt.Fprintf(a.stderr, "kyomei: the invite for %s is revoked; the line already sent opens nothing here\n", name)

		return nil
	}
	a.keyring.Events.Emit(ctx, observability.EventMemberRevoked, slog.String("member", gone.Name), slog.Bool("rotate", *rotate))
	fmt.Fprintf(a.stderr, "kyomei: %s removed\n", gone.Name)
	if !*rotate || gone.Pending {
		if len(gone.Accounts) > 0 {
			fmt.Fprintf(a.stderr, "kyomei: the badge it holds works until it expires; `--rotate` would end it now\n")
		}

		return nil
	}
	for _, number := range gone.Accounts {
		if _, err := a.keyring.Renewal.EnsureFresh(ctx, fmt.Sprint(number), 24*time.Hour); err != nil {
			return fmt.Errorf("rotating account %d: %w", number, err)
		}
	}
	_, err := a.keyring.Redeliver(ctx)
	fmt.Fprintf(a.stderr, "kyomei: accounts %v renewed; the badges %s held are dead\n", gone.Accounts, gone.Name)

	return err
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

package main

import (
	"context"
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
		return usageError{"team needs a subcommand: list, pending, invite, access, approve, assign, person, successor, revoke, usage"}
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
	case "person":
		return a.teamPerson(ctx, rest)
	case "successor":
		return a.teamSuccessor(ctx, rest)
	case "revoke":
		return a.teamRevoke(ctx, rest)
	case "usage":
		return a.teamUsage(ctx, rest)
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
	// Person is whose machine it is; the member's own name when the operator
	// named nobody.
	Person string `json:"person"`
	// Successor are the accounts whose login it holds a copy of, and
	// LastCopyAt when it last fetched them.
	Successor  []int      `json:"successor,omitempty"`
	LastCopyAt *time.Time `json:"lastCopyAt,omitempty"`
}

// inviteListView is an invite waiting to be used, as `team list` shows it:
// never its proof key, and the line and the code exist only at `team invite`.
type inviteListView struct {
	Name      string    `json:"name"`
	Accounts  []int     `json:"accounts"`
	ExpiresAt time.Time `json:"expiresAt"`
	Confirm   bool      `json:"confirm"`
	Person    string    `json:"person"`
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
	rows := personRows{}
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
			RequestedAt: m.RequestedAt, ApprovedAt: m.ApprovedAt, LastSeenAt: m.LastSeenAt, Person: m.PersonName(),
			Successor: m.Successor, LastCopyAt: m.LastCopyAt,
		})
	}
	state.ExpireInvites(a.now())
	invites := []inviteListView{}
	for _, inv := range state.Invites {
		invites = append(invites, inviteListView{Name: inv.Name, Accounts: inv.Accounts, ExpiresAt: inv.ExpiresAt, Confirm: inv.Confirm, Person: inv.PersonName()})
	}
	shared := sharedAccounts(state, joiner{}, nil, a.now())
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
		rows.add(inv.Person, inv.Name, fmt.Sprintf("%s\t-\tinvited\taccounts %v\texpires in %s", inv.Name, inv.Accounts, inv.ExpiresAt.Sub(a.now()).Round(time.Minute)))
	}
	for _, v := range views {
		seen := "-"
		if v.LastSeenAt != nil {
			seen = a.now().Sub(*v.LastSeenAt).Round(time.Second).String() + " ago"
		}
		rows.add(v.Person, v.Name, fmt.Sprintf("%s\t%s\t%s\taccounts %v\tseen %s", v.Name, v.Code, v.Status, v.Accounts, seen)+successorNote(v, a.now()))
	}
	rows.print(a.stdout)
	if !onlyPending {
		warnShared(a.stderr, shared)
	}

	return nil
}

func (a *app) teamApprove(ctx context.Context, args []string) error {
	code, rest := splitRef(args)
	flags := newFlags("team approve")
	refs := flags.String("accounts", "", "the accounts this member receives, comma-separated (number, alias or e-mail)")
	person := flags.String("person", "", "whose machine it is, when one person has several (\"me\": yours)")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	whose, err := personFlag(*person)
	if err != nil {
		return err
	}
	if code == "" {
		return usageError{"team approve needs CODE (and --accounts, unless an invite already named them)"}
	}
	var approved vault.Member
	var shared []sharedAccount
	err = a.store.Update(ctx, func(st *vault.State) error {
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
		if whose != "" {
			m.Person = whose
		}
		approved = *m
		shared = sharedAccounts(st, joining(*m), m.Accounts, a.now())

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
		shared = sharedAccounts(st, joining(*m), m.Accounts, a.now())

		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "kyomei: %s now receives accounts %v\n", assigned.Name, assigned.Accounts)
	warnShared(a.stderr, shared)

	return nil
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

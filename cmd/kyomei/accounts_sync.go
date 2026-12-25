package main

// Accounts sync (hub docs/ACCOUNTS-SYNC-PROPOSAL.md, 2026-12-15): kyomei is
// the one place that says which account each folder uses, which account is
// active, and which accounts are held out of the automatic choices. A frontend
// reads `list --json` and writes through these commands, and keeps no account
// reference of its own -- the reference Zeo kept named an account the CLI had
// removed, and the agent would not start.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// placedAccount is an account this machine can deliver, own or team, as a
// choice names it.
type placedAccount struct {
	Ref   string // "4" for an own slot, "t4" for the team's account 4
	Email string
	UUID  string
}

func (p placedAccount) asRef() strategy.AccountRef {
	return strategy.AccountRef{Ref: p.Ref, Email: p.Email, AccountUUID: p.UUID}
}

// folderView is one config directory in `list --json`: what it is bound to
// ("" when never bound, "active", "own-login" or an account reference) and
// what it holds now (the account last delivered, "" when nothing).
type folderView struct {
	ConfigDir string `json:"configDir"`
	Binding   string `json:"binding"`
	Holds     string `json:"holds"`
	// HeldUntil (0.12.0) is set while the folder is on hold (`kyomei hold`).
	HeldUntil *time.Time `json:"heldUntil,omitempty"`
}

// orphanView is a binding whose account left: was it named, its e-mail, and
// the accounts with the same identity that could take its place. Never
// re-bound on kyomei's own: two accounts may share an e-mail.
type orphanView struct {
	ConfigDir  string   `json:"configDir"`
	Was        string   `json:"was"`
	Email      string   `json:"email,omitempty"`
	Candidates []string `json:"candidates"`
}

// errNoActive is a folder following the active account when there is none.
var errNoActive = errors.New("the host's Claude Code holds none of kyomei's accounts, so there is no active account to follow; `kyomei switch REF` picks one")

func (a *app) placement() *strategy.PlacementStore {
	return &strategy.PlacementStore{Path: a.paths.PlacementFile}
}

// accounts is every account this machine can deliver: the vault's, then the
// team's.
func (a *app) accounts(state *vault.State) []placedAccount {
	var all []placedAccount
	for _, acct := range state.Accounts {
		all = append(all, placedAccount{Ref: strconv.Itoa(acct.Number), Email: acct.Email, UUID: acct.AccountUUID})
	}
	if member, ok, err := a.readMemberFile(); err == nil && ok {
		for _, t := range member.Team {
			all = append(all, placedAccount{Ref: "t" + strconv.Itoa(t.Number), Email: t.Email})
		}
	}

	return all
}

// resolvePlaced finds the account ref names: a team slot, or anything
// vault.Resolve takes (number, alias, e-mail), answered by its slot number.
func (a *app) resolvePlaced(state *vault.State, ref string) (placedAccount, error) {
	if _, ok := teamSlot(ref); ok {
		for _, p := range a.accounts(state) {
			if p.Ref == ref {
				return p, nil
			}
		}

		return placedAccount{}, fmt.Errorf("%w: %q is not among the team's accounts offered to this machine", vault.ErrNoSuchAccount, ref)
	}
	acct, err := state.Resolve(ref)
	if err != nil {
		return placedAccount{}, err
	}

	return placedAccount{Ref: strconv.Itoa(acct.Number), Email: acct.Email, UUID: acct.AccountUUID}, nil
}

// find is the account a recorded reference still names: same slot and same
// identity.
func find(all []placedAccount, ref strategy.AccountRef) (placedAccount, bool) {
	for _, p := range all {
		if p.Ref == ref.Ref && ref.Identifies(p.UUID, p.Email) {
			return p, true
		}
	}

	return placedAccount{}, false
}

// candidates are the accounts that could stand for a reference that names
// nothing any more: the same uuid, or with none recorded, the same e-mail.
func candidates(all []placedAccount, ref strategy.AccountRef) []string {
	out := []string{}
	for _, p := range all {
		if p.Ref == ref.Ref {
			continue
		}
		sameUUID := ref.AccountUUID != "" && p.UUID != "" && p.UUID == ref.AccountUUID
		sameEmail := ref.Email != "" && p.Email == ref.Email
		if sameUUID || sameEmail {
			out = append(out, p.Ref)
		}
	}

	return out
}

func isAccountBinding(b strategy.Binding) bool {
	return b.Ref != strategy.RefActive && b.Ref != strategy.RefOwnLogin
}

// activeRef is the active account as a reference: the own slot whose token
// the host holds (activeAccount), else the team slot the host's folder takes,
// else "".
func (a *app) activeRef() string {
	if n := a.activeAccount(); n != nil {
		return strconv.Itoa(*n)
	}
	host, err := a.pullTarget("")
	if err != nil {
		return ""
	}
	if member, ok, err := a.readMemberFile(); err == nil && ok {
		if n, registered := member.Folders[host.ConfigDir]; registered {
			return "t" + strconv.Itoa(n)
		}
	}

	return ""
}

// configDir is dir as kyomei records it: absolute and clean.
func (a *app) configDir(dir string) (string, error) {
	target, err := a.pullTarget(dir)
	if err != nil {
		return "", err
	}

	return target.ConfigDir, nil
}

// syncView fills list's accounts-sync fields.
func (a *app) syncView(state *vault.State, view *listView) {
	active := a.activeRef()
	if active != "" {
		view.ActiveAccount = &active
	}
	view.Folders, view.OrphanedBindings = []folderView{}, []orphanView{}
	view.WatchPaths = a.watchPaths()

	placement, err := a.placement().Read()
	if err != nil {
		fmt.Fprintln(a.stderr, "kyomei: reading the folder bindings:", err)
		placement = &strategy.PlacementFile{}
	}
	all := a.accounts(state)
	for i := range view.Accounts {
		entry, ok := placement.DisabledEntry(strconv.Itoa(view.Accounts[i].Number))
		view.Accounts[i].Disabled = ok && entry.Identifies(state.Accounts[i].AccountUUID, state.Accounts[i].Email)
	}
	for i := range view.TeamAccounts {
		entry, ok := placement.DisabledEntry(view.TeamAccounts[i].Slot)
		view.TeamAccounts[i].Disabled = ok && entry.Identifies("", view.TeamAccounts[i].Email)
		endsAt, _ := placement.PlanEnd(view.TeamAccounts[i].Slot, "", view.TeamAccounts[i].Email)
		view.TeamAccounts[i].PlanEndsAt = timePtr(endsAt)
	}

	holds := map[string]string{}
	for _, d := range state.Deliveries {
		holds[d.ConfigDir] = strconv.Itoa(d.Account)
	}
	if member, ok, err := a.readMemberFile(); err == nil && ok {
		for dir, n := range member.Folders {
			holds[dir] = "t" + strconv.Itoa(n)
		}
	}
	dirs := map[string]bool{}
	for dir := range holds {
		dirs[dir] = true
	}
	for dir := range placement.Bindings {
		dirs[dir] = true
	}
	for _, dir := range slices.Sorted(func(yield func(string) bool) {
		for dir := range dirs {
			if !yield(dir) {
				return
			}
		}
	}) {
		b := placement.Bindings[dir]
		folder := folderView{ConfigDir: dir, Binding: b.Ref, Holds: holds[dir]}
		if until, held := placement.HeldUntil(dir, a.now()); held {
			folder.HeldUntil = &until
		}
		view.Folders = append(view.Folders, folder)
		if b.Ref == "" || !isAccountBinding(b) {
			continue
		}
		if _, ok := find(all, b); !ok {
			view.OrphanedBindings = append(view.OrphanedBindings, orphanView{ConfigDir: dir, Was: b.Ref, Email: b.Email, Candidates: candidates(all, b)})
		}
	}
}

// watchPaths are the files a frontend watches to know kyomei's state changed:
// whatever any command here rewrites, and the host's credentials, which a
// login typed in Claude Code itself changes.
func (a *app) watchPaths() []string {
	paths := []string{a.paths.VaultFile, a.paths.PlacementFile, a.paths.PolicyFile, a.paths.MemberFile}
	if host, err := a.pullTarget(""); err == nil {
		paths = append(paths, host.Credentials())
	}

	return paths
}

// printOrphans tells a human reading `list` what --json says in
// orphanedBindings, with the command that fixes each.
func printOrphans(w io.Writer, orphans []orphanView) {
	for _, o := range orphans {
		switch len(o.Candidates) {
		case 0:
			fmt.Fprintf(w, "kyomei: %s is bound to account %s, which kyomei no longer holds; `kyomei bind --config-dir %s REF` (or --active) gives it another\n", o.ConfigDir, o.Was, o.ConfigDir)
		default:
			fmt.Fprintf(w, "kyomei: %s is bound to account %s, which kyomei no longer holds; %v has the same e-mail: `kyomei bind --config-dir %s %s`\n", o.ConfigDir, o.Was, o.Candidates, o.ConfigDir, o.Candidates[0])
		}
	}
}

// folderHolds answers whether dir holds one of kyomei's badges now.
func (a *app) folderHolds(state *vault.State, dir string) bool {
	if delivered(state, dir) {
		return true
	}
	member, ok, err := a.readMemberFile()
	if err != nil || !ok {
		return false
	}
	_, registered := member.Folders[dir]

	return registered
}

// deliverBound is `deliver --config-dir DIR` with no REF: the folder gets what
// its binding names, the active account when it has none (and from then on
// follows it).
func (a *app) deliverBound(ctx context.Context, dir string, asJSON bool) error {
	if err := a.refuseHostConfig(dir); err != nil {
		return err
	}
	configDir, err := a.configDir(dir)
	if err != nil {
		return err
	}
	placement, err := a.placement().Read()
	if err != nil {
		return err
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	b, bound := placement.Bindings[configDir]
	switch {
	case bound && b.Ref == strategy.RefOwnLogin:
		fmt.Fprintf(a.stderr, "kyomei: %s keeps its own login; nothing to deliver\n", configDir)

		return errNothingToDo
	case bound && isAccountBinding(b):
		all := a.accounts(state)
		if _, ok := find(all, b); !ok {
			orphans := []orphanView{{ConfigDir: configDir, Was: b.Ref, Email: b.Email, Candidates: candidates(all, b)}}
			printOrphans(a.stderr, orphans)

			return fmt.Errorf("%w: %s's account %s", vault.ErrNoSuchAccount, configDir, b.Ref)
		}

		return a.deliverRef(ctx, b.Ref, configDir, asJSON)
	}
	active := a.activeRef()
	if active == "" {
		return errNoActive
	}
	if err := a.deliverRef(ctx, active, configDir, asJSON); err != nil {
		return err
	}
	if !bound {
		return a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
			f.Bind(configDir, strategy.Binding{Ref: strategy.RefActive})

			return nil
		})
	}

	return nil
}

// recordExplicit is a deliver of a named account: the folder is bound to it
// from now on, the way a deliver typed by hand already moves a folder between
// the member's own accounts and the team's.
func (a *app) recordExplicit(ctx context.Context, ref, dir string) {
	configDir, err := a.configDir(dir)
	if err != nil {
		return
	}
	state, err := a.store.Read()
	if err != nil {
		return
	}
	placed, err := a.resolvePlaced(state, ref)
	if err != nil {
		return
	}
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		f.Bind(configDir, placed.asRef())

		return nil
	}); err != nil {
		fmt.Fprintln(a.stderr, "kyomei: the folder's binding was not recorded:", err)
	}
}

// setDisabled is `kyomei disable REF` and `kyomei enable REF`: the account is
// held out of the automatic swap and every automatic pick, or put back. It
// keeps its login, keeps being renewed, and stays an explicit choice.
func (a *app) setDisabled(ctx context.Context, args []string, disabled bool) error {
	verb := map[bool]string{true: "disable", false: "enable"}[disabled]
	ref, rest := splitRef(args)
	if err := parse(newFlags(verb), rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{verb + " needs REF"}
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	placed, err := a.resolvePlaced(state, ref)
	if err != nil {
		return err
	}
	changed := false
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		entry, was := f.DisabledEntry(placed.Ref)
		was = was && entry.Identifies(placed.UUID, placed.Email)
		changed = was != disabled
		f.SetDisabled(placed.asRef(), disabled)

		return nil
	}); err != nil {
		return err
	}
	if !changed {
		return errNothingToDo
	}
	fmt.Fprintf(a.stdout, "%s\t%sd\n", placed.Ref, verb)
	if number, err := strconv.Atoi(placed.Ref); err == nil && disabled {
		sayMembersKeep(a.stderr, state, number)
	}

	return nil
}

// sayMembersKeep names the members a `disable` here does not reach: each
// machine chooses for itself (coordinator's quota answer), and nothing else
// would tell the operator.
func sayMembersKeep(w io.Writer, state *vault.State, number int) {
	var names []string
	for i := range state.Members {
		if slices.Contains(state.Members[i].Accounts, number) {
			names = append(names, state.Members[i].Name)
		}
	}
	if len(names) == 0 {
		return
	}
	slices.Sort(names)
	fmt.Fprintf(w, "kyomei: this machine only: %s still receive account %d and may swap to it; `kyomei team assign NAME --accounts REF`, naming the accounts to keep, takes it from one\n",
		strings.Join(names, ", "), number)
}

// forgetAccount drops what is kept about a removed account outside the vault,
// so a later login that takes its number does not start out disabled, with a
// date its plan ends or with a reading of the one before it.
func (a *app) forgetAccount(ctx context.Context, number int) {
	if err := a.placement().Update(ctx, func(f *strategy.PlacementFile) error {
		ref := strategy.AccountRef{Ref: strconv.Itoa(number)}
		f.SetDisabled(ref, false)
		f.SetPlanEnd(ref, time.Time{})

		return nil
	}); err != nil {
		fmt.Fprintln(a.stderr, "kyomei: the removed account's disabled entry and plan date stay:", err)
	}
	if err := a.keyring.QuotaStore.Update(ctx, func(c *quota.Cache) error {
		c.Forget(number)

		return nil
	}); err != nil {
		fmt.Fprintln(a.stderr, "kyomei: the removed account's usage reading stays:", err)
	}
}

// syncMarks is what `list` appends to an account's status: active, disabled.
func syncMarks(active *string, ref string, disabled bool) string {
	marks := ""
	if active != nil && *active == ref {
		marks += ", active"
	}
	if disabled {
		marks += ", disabled"
	}

	return marks
}

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// schemaVersion is the one version of every --json payload (ROADMAP 0.11.2).
const schemaVersion = 1

// authVariables are cleared from a login's environment: any of them would
// make `claude auth login` -- or the session it opens -- use a different
// credential than the one being created (briefing 14 §2.1, the precedence).
var authVariables = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"CLAUDE_CODE_OAUTH_TOKEN",
	"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR",
	"CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
}

type accountView struct {
	Number     int        `json:"number"`
	Alias      string     `json:"alias,omitempty"`
	Email      string     `json:"email,omitempty"`
	AuthStatus string     `json:"authStatus"`
	PoolStatus string     `json:"poolStatus"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	Deliveries []string   `json:"deliveries"`

	// Renewal health (2026-12-02). NeedsLogin is the one a surface acts on:
	// true when only a fresh `kyomei add` of the account brings it back.
	NeedsLogin          bool       `json:"needsLogin"`
	QuarantinedAt       *time.Time `json:"quarantinedAt,omitempty"`
	LastRenewedAt       *time.Time `json:"lastRenewedAt,omitempty"`
	LastRenewError      string     `json:"lastRenewError,omitempty"`
	ConsecutiveFailures int        `json:"consecutiveFailures"`
	NotifiedAt          *time.Time `json:"notifiedAt,omitempty"`

	// ExportedAt is set once a full export carried the account away;
	// poolStatus is then "exported". AccessOnly marks an account restored
	// from an access-only export: usable until it expires, never renewed.
	ExportedAt *time.Time `json:"exportedAt,omitempty"`
	AccessOnly bool       `json:"accessOnly"`
	// LongLived (0.7.0) marks a slot added from a `claude setup-token`: access only, never
	// renewed, usage never read, expiresAt counted from the day it was added.
	LongLived bool `json:"longLived"`
	// Disabled (0.9.0): held out of the automatic swap and picks.
	Disabled bool `json:"disabled"`

	// Plan and Usage (0.5.0) come from the credential and kyomei's quota
	// cache; both optional, so a surface written for 0.4.0 still parses.
	Plan  *planView  `json:"plan,omitempty"`
	Usage *usageView `json:"usage,omitempty"`
}

type listView struct {
	SchemaVersion int `json:"schemaVersion"`
	// ActiveAccountNumber is the contract's single source of "active"
	// (06-interfaces.md §1.3): the vault account whose access token the
	// host's Claude Code holds, null when it holds none of them.
	ActiveAccountNumber *int          `json:"activeAccountNumber"`
	Accounts            []accountView `json:"accounts"`
	// TeamAccounts are what a coordinator offers this machine as a member
	// (member_folders.go); empty on a machine that joined none.
	TeamAccounts []teamAccountView `json:"teamAccounts"`

	// Accounts sync (0.9.0, accounts_sync.go). ActiveAccount is the active
	// account as a reference -- "2", or "t4" for the team's -- null when the
	// host holds none; activeAccountNumber keeps meaning an own slot only.
	ActiveAccount    *string      `json:"activeAccount"`
	Folders          []folderView `json:"folders"`
	OrphanedBindings []orphanView `json:"orphanedBindings"`
	WatchPaths       []string     `json:"watchPaths"`
}

// activeAccount answers which account the host holds. Listing must not fail
// because the host file is unreadable: the reason goes to stderr and the
// answer is null.
func (a *app) activeAccount() *int {
	host, err := platform.ResolveTarget("", a.getenv, a.home)
	if err != nil {
		fmt.Fprintln(a.stderr, "kyomei: finding the host's Claude Code config:", err)

		return nil
	}
	active, err := a.keyring.ActiveAccount(context.Background(), host)
	if err != nil {
		fmt.Fprintln(a.stderr, "kyomei: reading the host's active account:", err)

		return nil
	}

	return active
}

func (a *app) list(args []string) error {
	fs := newFlags("list")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, args, 0); err != nil {
		return err
	}

	state, err := a.store.Read()
	if err != nil {
		return err
	}
	view := listView{SchemaVersion: schemaVersion, Accounts: []accountView{}, TeamAccounts: a.teamAccountViews()}
	view.ActiveAccountNumber = a.activeAccount()
	cache, now := a.quotaCache(), a.now()
	for _, acct := range state.Accounts {
		described := a.describe(state, acct)
		usage, ok := cache.Of(acct.Number)
		described.Plan, described.Usage = describePlan(acct), describeUsage(usage, ok, now)
		view.Accounts = append(view.Accounts, described)
	}
	a.syncView(state, &view)

	if *asJSON {
		return writeJSON(a.stdout, view)
	}
	if len(view.Accounts) == 0 && len(view.TeamAccounts) == 0 {
		fmt.Fprintln(a.stderr, "kyomei: no accounts yet; add one with `kyomei add`")

		return errNothingToDo
	}

	for _, v := range view.Accounts {
		status := v.AuthStatus
		switch {
		case v.PoolStatus == "exported":
			status = "exported"
		case v.LongLived && v.ExpiresAt != nil:
			status += " (setup token, until " + v.ExpiresAt.Format("2006-01-02") + ")"
		case v.AccessOnly:
			status += " (access only)"
		}
		status += syncMarks(view.ActiveAccount, strconv.Itoa(v.Number), v.Disabled)
		fmt.Fprintf(a.stdout, "%d\t%s\t%s\t%s\t%d dir(s)\n", v.Number, orDash(v.Alias), orDash(v.Email), status, len(v.Deliveries))
	}
	// The team's accounts after the member's own: tN is what `deliver` takes.
	for _, t := range view.TeamAccounts {
		fmt.Fprintf(a.stdout, "%s\t-\t%s\tteam%s\t%d dir(s)\n", t.Slot, orDash(t.Email), syncMarks(view.ActiveAccount, t.Slot, t.Disabled), len(t.Folders))
	}
	printOrphans(a.stderr, view.OrphanedBindings)

	return nil
}

func (a *app) describe(state *vault.State, acct vault.Account) accountView {
	view := accountView{
		Number: acct.Number, Alias: acct.Alias, Email: acct.Email, PoolStatus: "eligible", Deliveries: []string{},
		NeedsLogin: acct.Quarantined, QuarantinedAt: acct.QuarantinedAt, LastRenewedAt: acct.LastRenewedAt,
		LastRenewError: acct.LastRenewError, ConsecutiveFailures: acct.ConsecutiveFailures, NotifiedAt: acct.NotifiedAt,
		ExportedAt: acct.ExportedAt, AccessOnly: !acct.HasRefreshToken(), LongLived: acct.LongLived,
	}
	for _, d := range state.Deliveries {
		if d.Account == acct.Number {
			view.Deliveries = append(view.Deliveries, d.ConfigDir)
		}
	}
	if acct.Quarantined {
		view.AuthStatus, view.PoolStatus = "invalid_grant", "quarantined"

		return view
	}
	if acct.ExportedAt != nil {
		view.PoolStatus = "exported"
	}
	left, err := a.keyring.Renewal.Remaining(acct.OAuth)
	switch {
	case err != nil, left <= 0:
		// Expired is normal for an idle slot: the next delivery renews it.
		view.AuthStatus = "expired"
	case left < time.Hour:
		view.AuthStatus = "expiring"
	default:
		view.AuthStatus = "valid"
	}
	if err == nil {
		at := a.keyring.Renewal.Now().Add(left).UTC().Truncate(time.Second)
		view.ExpiresAt = &at
	}

	return view
}

// add logs in to an account in a scratch configuration directory and moves
// the result into the vault. A fresh login is a token family of its own, so it
// is safe beside any other login of the same account -- unlike a copy, which
// shares one single-use refresh token (README, "Why it has to exist").
func (a *app) add(ctx context.Context, args []string) error {
	fs := newFlags("add")
	alias := fs.String("alias", "", "a name to refer to the account by")
	email := fs.String("email", "", "pre-fill the login page's e-mail")
	setupToken := fs.Bool("setup-token", false, "store a one-year token from `claude setup-token` instead of logging in")
	tokenFile := fs.String("token-file", "", "with --setup-token: read the token from FILE (- for stdin) instead of the terminal")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	if *setupToken {
		return a.addSetupToken(ctx, *tokenFile, *alias)
	}
	if *tokenFile != "" {
		return usageError{"--token-file goes with --setup-token"}
	}

	claude := a.getenv("KYOMEI_CLAUDE")
	if claude == "" {
		found, err := exec.LookPath("claude")
		if err != nil {
			return fmt.Errorf("finding the claude CLI on PATH (set KYOMEI_CLAUDE to its path): %w", err)
		}
		claude = found
	}

	scratch, err := os.MkdirTemp("", "kyomei-login-*")
	if err != nil {
		return fmt.Errorf("creating a scratch configuration directory: %w", err)
	}
	// The scratch directory holds a refresh token once the login succeeds;
	// removing it is what leaves the vault as its only copy.
	defer func() { _ = os.RemoveAll(scratch) }()

	loginArgs := []string{"auth", "login", "--claudeai"}
	if *email != "" {
		loginArgs = append(loginArgs, "--email", *email)
	}
	login := exec.CommandContext(ctx, claude, loginArgs...)
	login.Env = append(withoutAuth(os.Environ()), "CLAUDE_CONFIG_DIR="+scratch)
	login.Stdin, login.Stdout, login.Stderr = os.Stdin, a.stderr, a.stderr
	fmt.Fprintln(a.stderr, "kyomei: opening the Claude login; finish it in the browser")
	if err := login.Run(); err != nil {
		return fmt.Errorf("claude auth login did not finish: %w", err)
	}

	stored, created, err := a.keyring.Adopt(ctx, scratch, *alias, false)
	if err != nil {
		return err
	}
	verb := "updated"
	if created {
		verb = "added"
	}
	fmt.Fprintf(a.stderr, "kyomei: %s account %d (%s)\n", verb, stored.Number, orDash(stored.Email))
	fmt.Fprintln(a.stdout, stored.Number)

	return nil
}

func (a *app) importDir(ctx context.Context, args []string) error {
	fs := newFlags("import")
	dir := fs.String("config-dir", "", "the Claude Code configuration directory to take the login from")
	alias := fs.String("alias", "", "a name to refer to the account by")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	if *dir == "" {
		return usageError{"import needs --config-dir"}
	}
	if err := a.refuseHostConfig(*dir); err != nil {
		return err
	}

	stored, created, err := a.keyring.Adopt(ctx, *dir, *alias, true)
	if err != nil {
		return err
	}
	verb := "updated"
	if created {
		verb = "added"
	}
	fmt.Fprintf(a.stderr, "kyomei: %s account %d (%s); %s now holds a badge\n", verb, stored.Number, orDash(stored.Email), *dir)
	fmt.Fprintln(a.stdout, stored.Number)

	return nil
}

// refuseHostConfig keeps `import` and `deliver` away from the host's own
// Claude Code -- ~/.claude, or the directory CLAUDE_CONFIG_DIR names. Its
// global config lives elsewhere than a jail's and a live session holds its
// locks; `kyomei switch` is the command that writes it, archiving the login
// that is there first.
func (a *app) refuseHostConfig(dir string) error {
	host, err := platform.ResolveTarget("", a.getenv, a.home)
	if err != nil {
		// No home and no CLAUDE_CONFIG_DIR: there is no host to protect.
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}
	target, err := platform.ResolveTarget(filepath.Clean(abs), a.getenv, a.home)
	if err != nil {
		return err
	}
	if target.ConfigDir == host.ConfigDir {
		return fmt.Errorf("refusing %s, the host's own Claude Code; use `kyomei switch REF` to log it in as another account", host.ConfigDir)
	}

	return nil
}

func (a *app) deliver(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	fs := newFlags("deliver")
	dir := fs.String("config-dir", "", "the Claude Code configuration directory to write the badge into")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, rest, 0); err != nil {
		return err
	}
	if *dir == "" {
		return usageError{"deliver needs --config-dir"}
	}
	if err := refuseZeoProjectRoot(*dir); err != nil {
		return err
	}
	// No REF: the folder gets what kyomei holds for it (accounts_sync.go).
	if ref == "" {
		return a.deliverBound(ctx, *dir, *asJSON)
	}
	if err := a.deliverRef(ctx, ref, *dir, *asJSON); err != nil {
		return err
	}
	a.recordExplicit(ctx, ref, *dir)

	return nil
}

// deliverRef writes REF's badge into dir and prints the answer.
func (a *app) deliverRef(ctx context.Context, ref, dir string, asJSON bool) error {
	if number, ok := teamSlot(ref); ok {
		return a.deliverTeam(ctx, number, dir, asJSON, false)
	}
	if err := a.refuseHostConfig(dir); err != nil {
		return err
	}

	// DeliverChoice: an agent start asks for the settings' account every
	// time, and the directory's policy may know better (strategy.Choose).
	delivered, err := a.keyring.DeliverChoice(ctx, ref, dir)
	if err != nil {
		if asJSON {
			a.printNeedsLogin(err)
		}

		return err
	}
	// One of the member's own accounts, asked for by name: the folder is
	// theirs now, and the team's watch stops writing it.
	a.releaseFromTeam(ctx, dir, "kyomei: %s was a team folder; it holds one of your own accounts now, and the team's `pull --watch` stops writing it\n")
	if r := delivered.Redirect; r != nil {
		fmt.Fprintf(a.stderr, "kyomei: account %d is at %.0f %% of its %s window, this folder's limit: %s account %d\n",
			delivered.Requested, r.Percent, r.Window, redirectVerb(r.Reason), delivered.Account)
	}
	// Deliver already rewrote the account's other directories if it renewed
	// it; other accounts are the timer's business, not an agent start's.
	if delivered.Siblings != nil {
		fmt.Fprintln(a.stderr, "kyomei: redelivering to the account's other directories:", delivered.Siblings)
	}

	if asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int `json:"schemaVersion"`
			Delivered     any `json:"delivered"`
		}{schemaVersion, delivered})
	}
	fmt.Fprintf(a.stdout, "%d\t%s\t%s\n", delivered.Account, delivered.ConfigDir, delivered.ExpiresAt.UTC().Format(time.RFC3339))

	return nil
}

// redirectVerb says what a redirected delivery did, for the line on stderr.
func redirectVerb(reason string) string {
	if reason == strategy.ReasonKept {
		return "kept on"
	}

	return "moved to"
}

func (a *app) redeliver(ctx context.Context, args []string) error {
	if err := parse(newFlags("redeliver"), args, 0); err != nil {
		return err
	}
	written, err := a.keyring.Redeliver(ctx)
	if err != nil {
		return err
	}
	if written == 0 {
		return errNothingToDo
	}
	fmt.Fprintln(a.stdout, written)

	return nil
}

func (a *app) forget(ctx context.Context, args []string) error {
	fs := newFlags("forget")
	dir := fs.String("config-dir", "", "the directory to drop from the redelivery list")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	if *dir == "" {
		return usageError{"forget needs --config-dir"}
	}
	forgotten, ok, err := a.keyring.Forget(ctx, *dir)
	if err != nil {
		return err
	}
	// The same folder may be a team folder instead: dropping it there is
	// what stops the watch from writing it.
	if a.releaseFromTeam(ctx, *dir, "") && !ok {
		target, err := a.pullTarget(*dir)
		if err != nil {
			return err
		}
		forgotten, ok = target.ConfigDir, true
	}
	if !ok {
		return errNothingToDo
	}
	fmt.Fprintln(a.stdout, forgotten)

	return nil
}

func (a *app) renew(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	if err := parse(newFlags("renew"), rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{"renew needs REF"}
	}
	if state, err := a.store.Read(); err == nil {
		if held, err := state.Resolve(ref); err == nil && held.LongLived {
			return fmt.Errorf("account %d is a setup token: it cannot be renewed, only replaced (claude setup-token, then kyomei add --setup-token)", held.Number)
		}
	}
	// A minimum life longer than any token forces the renewal.
	account, err := a.keyring.Renewal.EnsureFresh(ctx, ref, 24*time.Hour)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, account.Number)

	_, err = a.keyring.Redeliver(ctx)

	return err
}

func (a *app) remove(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	if err := parse(newFlags("remove"), rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{"remove needs REF"}
	}

	var removed int
	err := a.store.Update(ctx, func(st *vault.State) error {
		account, err := st.Resolve(ref)
		if err != nil {
			return err
		}
		removed = account.Number
		st.Remove(account.Number)

		return nil
	})
	if err != nil {
		return err
	}
	a.dropDisabled(ctx, strconv.Itoa(removed))
	fmt.Fprintf(a.stderr, "kyomei: removed account %d; directories it was delivered to keep their badge until it expires\n", removed)

	return nil
}

// alias names a slot (ROADMAP 0.13). Directories already delivered keep working: a delivery is
// recorded by slot number, never by the alias it was asked for.
func (a *app) alias(ctx context.Context, args []string) error {
	if len(args) != 2 {
		return usageError{"alias needs REF and NAME"}
	}
	ref, name := args[0], strings.TrimSpace(args[1])

	var number int
	err := a.store.Update(ctx, func(st *vault.State) error {
		account, err := st.Resolve(ref)
		if err != nil {
			return err
		}
		if err := st.ValidateAlias(name, account.Number); err != nil {
			return err
		}
		account.Alias = name
		number = account.Number

		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "kyomei: account %d is now %q\n", number, name)

	return nil
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	return fs
}

func parse(fs *flag.FlagSet, args []string, positional int) error {
	if err := fs.Parse(args); err != nil {
		return usageError{fmt.Sprintf("%s: %v", fs.Name(), err)}
	}
	if fs.NArg() != positional {
		return usageError{fmt.Sprintf("%s: unexpected arguments %q", fs.Name(), fs.Args())}
	}

	return nil
}

// splitRef takes the leading positional REF, so flags may follow it.
func splitRef(args []string) (string, []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", args
	}

	return args[0], args[1:]
}

func withoutAuth(env []string) []string {
	kept := env[:0:0]
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "CLAUDE_CONFIG_DIR" || slices.Contains(authVariables, name) {
			continue
		}
		kept = append(kept, entry)
	}

	return kept
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	return enc.Encode(v)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

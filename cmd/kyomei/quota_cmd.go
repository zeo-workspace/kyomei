package main

import (
	"context"
	"fmt"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

// windowView is one usage window in the JSON contract, with what a surface
// would otherwise compute itself: how far ahead of the window's time its use
// runs, and when it fills at that pace.
type windowView struct {
	Name            string     `json:"name"`
	Percent         float64    `json:"percent"`
	ResetsAt        *time.Time `json:"resetsAt,omitempty"`
	PacePoints      *float64   `json:"pacePoints,omitempty"`
	ProjectedFullAt *time.Time `json:"projectedFullAt,omitempty"`
}

// usageView is an account's usage in `list --json` and `quota --json`. It is
// optional in both: an account never read has none, and a surface written for
// 0.4.0 ignores it.
type usageView struct {
	Windows []windowView `json:"windows"`
	Extra   *quota.Extra `json:"extra,omitempty"`
	// ExtraUsage is "on", "off" or "unknown"; only "off" is sure not to bill.
	ExtraUsage string `json:"extraUsage"`
	// PausedAt is when the account's login was confirmed refused: no folder
	// is moved to it on its own until a read succeeds.
	PausedAt    *time.Time `json:"pausedAt,omitempty"`
	ReadAt      *time.Time `json:"readAt,omitempty"`
	LastError   string     `json:"lastError,omitempty"`
	LastErrorAt *time.Time `json:"lastErrorAt,omitempty"`
	NextReadAt  *time.Time `json:"nextReadAt,omitempty"`
}

type planView struct {
	Subscription string `json:"subscription,omitempty"`
	Tier         string `json:"tier,omitempty"`
}

type quotaAccountView struct {
	Number int        `json:"number"`
	Alias  string     `json:"alias,omitempty"`
	Email  string     `json:"email,omitempty"`
	Plan   *planView  `json:"plan,omitempty"`
	Usage  *usageView `json:"usage,omitempty"`
	planStanding
}

type quotaListView struct {
	SchemaVersion int                `json:"schemaVersion"`
	Accounts      []quotaAccountView `json:"accounts"`
	// Pool (after 0.12.0) is the forecast for the accounts of each plan together.
	Pool   []poolView                `json:"pool"`
	Polled []coordinator.QuotaPolled `json:"polled,omitempty"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}

	return &t
}

// describeUsage turns a cache entry into its view at now.
func describeUsage(usage quota.AccountUsage, ok bool, now time.Time) *usageView {
	if !ok {
		return nil
	}
	view := &usageView{
		Windows: []windowView{}, LastError: usage.LastError,
		LastErrorAt: timePtr(usage.LastErrorAt), NextReadAt: timePtr(usage.NextReadAt),
		ExtraUsage: usage.Reading.ExtraUsage().String(), PausedAt: timePtr(usage.RefusedAt),
	}
	if r := usage.Reading; r != nil {
		view.ReadAt, view.Extra = timePtr(r.ReadAt), r.Extra
		for _, w := range r.Windows {
			wv := windowView{Name: w.Name, Percent: w.Percent, ResetsAt: timePtr(w.ResetsAt)}
			if pace, ok := w.Pace(now); ok {
				wv.PacePoints = &pace
			}
			if full, ok := w.ProjectedFull(now); ok {
				wv.ProjectedFullAt = &full
			}
			view.Windows = append(view.Windows, wv)
		}
	}

	return view
}

func describePlan(acct vault.Account) *planView {
	plan := credential.ReadPlan(acct.OAuth)
	if plan == (credential.Plan{}) {
		return nil
	}

	return &planView{Subscription: plan.Subscription, Tier: plan.Tier}
}

// quotaCache reads the usage cache; a cache that cannot be read is an empty
// one, since every reading in it can be read again.
func (a *app) quotaCache() *quota.Cache {
	cache, err := a.keyring.QuotaStore.Read()
	if err != nil {
		return &quota.Cache{}
	}

	return cache
}

// quota shows each account's usage, from the cache unless --refresh asks the
// endpoint for the accounts whose read is due (all of them with --all).
func (a *app) quota(ctx context.Context, args []string) error {
	fs := newFlags("quota")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	refresh := fs.Bool("refresh", false, "read the accounts whose read is due first")
	all := fs.Bool("all", false, "with --refresh, read every account (a 429 is still waited out)")
	verbose := fs.Bool("verbose", false, "show each folder's configuration directory in full")
	if err := parse(fs, args, 0); err != nil {
		return err
	}

	view := quotaListView{SchemaVersion: schemaVersion, Accounts: []quotaAccountView{}}
	if *refresh {
		polled, err := a.keyring.PollQuota(ctx, *all)
		if err != nil {
			return err
		}
		view.Polled = polled
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	cache, now := a.quotaCache(), a.now()
	standings := a.planStandings(state, cache)
	view.Pool = a.poolViews(now)
	for _, acct := range state.Accounts {
		usage, ok := cache.Of(acct.Number)
		view.Accounts = append(view.Accounts, quotaAccountView{
			Number: acct.Number, Alias: acct.Alias, Email: acct.Email,
			Plan: describePlan(acct), Usage: describeUsage(usage, ok, now), planStanding: standings[acct.Number],
		})
	}

	if *asJSON {
		return writeJSON(a.stdout, view)
	}
	if len(view.Accounts) == 0 {
		fmt.Fprintln(a.stderr, "kyomei: no accounts yet; add one with `kyomei add`")

		return errNothingToDo
	}
	accounts := make([]accountView, 0, len(state.Accounts))
	for i, acct := range state.Accounts {
		described := a.describe(state, acct)
		described.Plan, described.Usage, described.planStanding = view.Accounts[i].Plan, view.Accounts[i].Usage, view.Accounts[i].planStanding
		accounts = append(accounts, described)
	}
	a.printQuota(accounts, a.activeAccount(), a.sessions(), now, *verbose)
	for i, p := range view.Pool {
		if i == 0 {
			fmt.Fprintln(a.stdout)
		}
		fmt.Fprintln(a.stdout, poolLine(p, aliasesOf(state), now))
	}

	return nil
}

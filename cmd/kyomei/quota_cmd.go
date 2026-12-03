package main

import (
	"context"
	"fmt"
	"strings"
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
	Windows     []windowView `json:"windows"`
	Extra       *quota.Extra `json:"extra,omitempty"`
	ReadAt      *time.Time   `json:"readAt,omitempty"`
	LastError   string       `json:"lastError,omitempty"`
	LastErrorAt *time.Time   `json:"lastErrorAt,omitempty"`
	NextReadAt  *time.Time   `json:"nextReadAt,omitempty"`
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
}

type quotaListView struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Accounts      []quotaAccountView        `json:"accounts"`
	Polled        []coordinator.QuotaPolled `json:"polled,omitempty"`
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
	for _, acct := range state.Accounts {
		usage, ok := cache.Of(acct.Number)
		view.Accounts = append(view.Accounts, quotaAccountView{
			Number: acct.Number, Alias: acct.Alias, Email: acct.Email,
			Plan: describePlan(acct), Usage: describeUsage(usage, ok, now),
		})
	}

	if *asJSON {
		return writeJSON(a.stdout, view)
	}
	if len(view.Accounts) == 0 {
		fmt.Fprintln(a.stderr, "kyomei: no accounts yet; add one with `kyomei add`")

		return errNothingToDo
	}
	for _, v := range view.Accounts {
		fmt.Fprintf(a.stdout, "%d\t%s\t%s\n", v.Number, orDash(v.Alias), usageLine(v.Usage, now))
	}

	return nil
}

// usageLine is one account's usage for a terminal: each window and how old
// the reading is.
func usageLine(u *usageView, now time.Time) string {
	if u == nil {
		return "not read yet"
	}
	parts := make([]string, 0, len(u.Windows)+1)
	for _, w := range u.Windows {
		name := strings.TrimPrefix(strings.TrimPrefix(w.Name, quota.ModelPrefix), "seven_day_")
		switch w.Name {
		case quota.FiveHour:
			name = "5h"
		case "seven_day":
			name = "7d"
		}
		part := fmt.Sprintf("%s %.0f%%", name, w.Percent)
		if w.ResetsAt != nil {
			part += " (resets " + w.ResetsAt.Local().Format("Mon 15:04") + ")"
		}
		parts = append(parts, part)
	}
	if u.ReadAt != nil {
		parts = append(parts, "read "+now.Sub(*u.ReadAt).Round(time.Minute).String()+" ago")
	}
	if u.LastError != "" {
		parts = append(parts, "last read failed: "+u.LastError)
	}

	return strings.Join(parts, " · ")
}

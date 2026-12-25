package main

import (
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

type accountView struct {
	Number     int        `json:"number"`
	Alias      string     `json:"alias,omitempty"`
	Email      string     `json:"email,omitempty"`
	AuthStatus string     `json:"authStatus"`
	PoolStatus string     `json:"poolStatus"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	Deliveries []string   `json:"deliveries"`
	// LoginExpiresAt (0.12.0) is when the login itself ends, absent when the
	// credential does not say. ExpiresAt is the access token's, hours away.
	LoginExpiresAt *time.Time `json:"loginExpiresAt,omitempty"`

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

	// CopyBehind: a successor renewed the account and its new login has not
	// arrived; poolStatus is then "behind".
	CopyBehind bool `json:"copyBehind,omitempty"`

	// Plan and Usage (0.5.0) come from the credential and kyomei's quota
	// cache; both optional, so a surface written for 0.4.0 still parses.
	Plan  *planView  `json:"plan,omitempty"`
	Usage *usageView `json:"usage,omitempty"`
	planStanding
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
	} else if acct.Copy.IsBehind() {
		view.PoolStatus, view.CopyBehind = "behind", true
	}
	if until, known := loginExpiry(acct); known {
		until = until.UTC().Truncate(time.Second)
		view.LoginExpiresAt = &until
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

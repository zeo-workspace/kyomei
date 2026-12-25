package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

// quotaMinLife is the life a token must have left to read usage with it. A
// read is one request, so ten minutes is ample; a shorter token is renewed
// first, the same way a delivery would.
const quotaMinLife = 10 * time.Minute

// throttled is a 429's failure code (quota.FailureCode).
const throttled = "http-429"

// QuotaPolled is one account's part of a poll.
type QuotaPolled struct {
	Account int `json:"account"`
	// Read is true when the endpoint was asked; Error is its failure code then.
	Read  bool   `json:"read"`
	Error string `json:"error,omitempty"`
	// Skipped says why the account was not read: not-due, backing-off (a
	// 429 still in its wait, which even a forced poll honours), quarantined,
	// exported, or token (no usable token).
	Skipped string `json:"skipped,omitempty"`
}

// PollQuota reads the usage of every account whose read is due -- every
// account when force is set, except one still waiting out a 429. kyomei is the
// one reader per account on this machine: N Zeo projects on one account used
// to poll it N times and drew 429s (Zeo 0.43.0).
func (k *Keyring) PollQuota(ctx context.Context, force bool) ([]QuotaPolled, error) {
	if k.Quota == nil || k.QuotaStore == nil {
		return nil, errors.New("coordinator: no quota reader configured")
	}
	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	cache, err := k.QuotaStore.Read()
	if err != nil {
		return nil, err
	}
	now := k.Renewal.Now()
	inUse := k.accountsInUse(state)

	polled := make([]QuotaPolled, 0, len(state.Accounts))
	for _, account := range state.Accounts {
		p := QuotaPolled{Account: account.Number}
		usage, seen := cache.Of(account.Number)
		switch {
		case account.Quarantined:
			p.Skipped = "quarantined"
		case account.ExportedAt != nil:
			p.Skipped = "exported"
		case account.Copy.IsBehind():
			p.Skipped = "copy-behind"
		case account.LongLived:
			// A setup token's scope is inference only: the usage endpoint refuses it (probe
			// of 2026-12-06), and a refused read every interval would only cost a 429.
			p.Skipped = "long-lived"
		case seen && usage.LastError == throttled && now.Before(usage.NextReadAt):
			p.Skipped = "backing-off"
		case !force && inUse[account.Number] && !cache.DueInUse(account.Number, now):
			p.Skipped = "not-due"
		case !force && !inUse[account.Number] && !cache.Due(account.Number, now):
			p.Skipped = "not-due"
		}
		if p.Skipped == "" {
			p = k.pollOne(ctx, account.Number)
			// Whether the usage came or not: a plan that ended can refuse it.
			// After a 429 nothing more is asked with that account.
			if p.Read && p.Error != throttled {
				k.readPlan(ctx, account.Number)
			}
		}
		polled = append(polled, p)
	}

	return polled, nil
}

// accountsInUse is the accounts delivered to a configuration directory a
// running Claude Code reads, and the accounts assigned to a team member.
func (k *Keyring) accountsInUse(state *vault.State) map[int]bool {
	inUse := map[int]bool{}
	for number := range k.liveSessions(state) {
		inUse[number] = true
	}
	// An account a member receives is in use on a machine this one cannot
	// see, and that member's swap is decided on this machine's reading.
	for _, number := range state.AssignedAccounts() {
		inUse[number] = true
	}

	return inUse
}

// readableAccount is account number with a token that lives long enough for a
// request, renewed first when it does not.
func (k *Keyring) readableAccount(ctx context.Context, number int) (vault.Account, error) {
	ref := strconv.Itoa(number)
	prior := k.accessTokenOf(ref)
	account, err := k.Renewal.EnsureFresh(ctx, ref, quotaMinLife)
	if err != nil {
		return vault.Account{}, err
	}
	if current := accessTokenIn(account.OAuth); prior != "" && current != "" && prior != current {
		// The renewal revoked the old access token: every badge of this
		// account must be rewritten, as a renewing delivery does.
		_, _ = k.redeliverAccount(ctx, number, "")
	}

	return account, nil
}

// pollOne reads one account and records the answer.
func (k *Keyring) pollOne(ctx context.Context, number int) QuotaPolled {
	p := QuotaPolled{Account: number}
	account, err := k.readableAccount(ctx, number)
	if err != nil {
		p.Skipped = "token"
		k.emit(ctx, observability.EventPollThrottled, number, slog.String("reason", "token"))

		return p
	}
	accessToken := accessTokenIn(account.OAuth)
	if accessToken == "" {
		p.Skipped = "token"

		return p
	}

	reading, readErr := k.Quota.Read(ctx, accessToken)
	refused := false
	if quota.FailureCode(readErr) == unauthorized {
		reading, refused, readErr = k.confirmRefusal(ctx, number, accessToken, readErr)
	}
	p.Read = true
	p.Error = quota.FailureCode(readErr)
	var before, after quota.AccountUsage
	if err := k.QuotaStore.Update(ctx, func(c *quota.Cache) error {
		before, _ = c.Of(number)
		c.Record(number, reading, readErr, k.Renewal.Now())
		if refused {
			c.Refuse(number, k.Renewal.Now())
		}
		after, _ = c.Of(number)

		return nil
	}); err != nil {
		p.Error = fmt.Sprintf("cache: %v", err)
	}
	k.noteRefusal(ctx, number, before.Paused(), after.Paused())

	if readErr != nil {
		k.emit(ctx, observability.EventPollThrottled, number, slog.String("reason", p.Error))
	} else {
		k.emit(ctx, observability.EventPoll, number, slog.Int("windows", len(reading.Windows)))
	}

	return p
}

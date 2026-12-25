package coordinator

// resets.go: the banked usage-limit resets of the accounts, shown and used by
// hand (`kyomei resets`). A use cannot be undone and its answer can be lost, so
// everything here errs on the side of not sending.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrNoResets reports an account with no banked reset at all.
var ErrNoResets = errors.New("coordinator: the account has no banked limit reset")

// ErrResetRefused reports a use that was not asked for because the account or
// the grant does not allow it now. The CLI maps it to exit 3.
var ErrResetRefused = errors.New("coordinator: limit reset refused")

// AccountResets is one account's banked resets.
type AccountResets struct {
	Account vault.Account
	Status  quota.ResetStatus
	// Pending is a use that never got a definite answer.
	Pending *quota.PendingReset
	// Skipped says why the account was not asked about (QuotaPolled's words),
	// Error the failure code of a read that was made.
	Skipped string
	Error   string
}

// ListResets reads the banked resets of account ref, or of every account when
// ref is empty. It uses nothing.
func (k *Keyring) ListResets(ctx context.Context, ref string) ([]AccountResets, error) {
	if k.Resets == nil || k.ResetStore == nil {
		return nil, errors.New("coordinator: no resets client configured")
	}
	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	accounts := state.Accounts
	if ref != "" {
		account, err := state.Resolve(ref)
		if err != nil {
			return nil, err
		}
		accounts = []vault.Account{*account}
	}
	cache := &quota.Cache{}
	if k.QuotaStore != nil {
		if cache, err = k.QuotaStore.Read(); err != nil {
			return nil, err
		}
	}

	listed := make([]AccountResets, 0, len(accounts))
	for _, account := range accounts {
		one := AccountResets{Account: account}
		if key, _ := resetKey(account); key != "" {
			pending, open, err := k.ResetStore.Pending(key)
			if err != nil {
				return nil, err
			}
			if open {
				one.Pending = &pending
			}
		}
		usage, _ := cache.Of(account.Number)
		switch {
		case account.Quarantined:
			one.Skipped = "quarantined"
		case account.ExportedAt != nil:
			one.Skipped = "exported"
		case account.Copy.IsBehind():
			one.Skipped = "copy-behind"
		case account.LongLived:
			one.Skipped = "long-lived"
		case usage.LastError == "http-429" && k.Renewal.Now().Before(usage.NextReadAt):
			// The list is on the usage endpoint, under the same limit.
			one.Skipped = "backing-off"
		default:
			k.readResets(ctx, &one)
		}
		listed = append(listed, one)
	}

	return listed, nil
}

func (k *Keyring) readResets(ctx context.Context, one *AccountResets) {
	fresh, err := k.readableAccount(ctx, one.Account.Number)
	if err != nil {
		one.Skipped = "token"

		return
	}
	status, err := k.Resets.Resets(ctx, accessTokenIn(fresh.OAuth))
	one.Status, one.Error = status, quota.FailureCode(err)
}

// resetKey names account's limits -- a login in an organization, whatever slot
// it is in -- and answers that organization. Both are "" when the stored
// identity names none.
func resetKey(account vault.Account) (key, organization string) {
	identity, err := credential.ReadIdentity(account.Identity)
	if err != nil || !quota.ValidOrganization(identity.OrganizationUUID) {
		return "", ""
	}
	owner := identity.AccountUUID
	if owner == "" {
		owner = strconv.Itoa(account.Number)
	}

	return owner + "/" + identity.OrganizationUUID, identity.OrganizationUUID
}

// ResetPlan is the use about to be asked for, for the operator to say yes to.
type ResetPlan struct {
	Account vault.Account
	Status  quota.ResetStatus
	// Grant is the one to use. A pending request's grant may no longer be
	// listed: then only its ID is known.
	Grant  quota.ResetGrant
	Listed bool
	// Pending is set when this sends an earlier request again.
	Pending *quota.PendingReset
}

// ResetSpent is what became of a use.
type ResetSpent struct {
	Account int
	GrantID string
	Outcome quota.ResetOutcome
	// Reason is the server's word, or the failure code of the request.
	Reason string
	// Definite is false while it is not known whether a reset was used; the
	// request then stays pending.
	Definite bool
	// Sent is false when the server's list already settled an earlier
	// request, Resent true when that request went out again.
	Sent   bool
	Resent bool
	// SentAt is when the request first left.
	SentAt        time.Time
	Cleared       []string
	Left          *int
	CooldownUntil time.Time
	// Usage is the usage read that followed a reset that took effect.
	Usage *QuotaPolled
	// Record is why the settled request could not be dropped from the file.
	Record error
}

// SpendReset uses one banked reset of account ref: grantID, or the only one
// usable now when it is empty. confirm sees the plan and must answer nil for
// anything to be sent; there is no way in without it.
//
// The request is on disk before it leaves, and leaves once. Without a definite
// answer it stays there, and the next call for the account sends the same ids
// again instead of choosing a grant: the server recognises them, where a new
// request could use a second reset.
func (k *Keyring) SpendReset(ctx context.Context, ref, grantID string, confirm func(ResetPlan) error) (ResetSpent, error) {
	if k.Resets == nil || k.ResetStore == nil || confirm == nil {
		return ResetSpent{}, errors.New("coordinator: using a reset needs a resets client and somebody to confirm it")
	}
	state, err := k.Store.Read()
	if err != nil {
		return ResetSpent{}, err
	}
	account, err := state.Resolve(ref)
	if err != nil {
		return ResetSpent{}, err
	}
	number := account.Number
	if account.LongLived {
		return ResetSpent{}, fmt.Errorf("%w: account %d is a setup token, which cannot read or use them", ErrResetRefused, number)
	}
	release, err := k.ResetStore.Hold(ctx, number)
	if err != nil {
		return ResetSpent{}, err
	}
	defer release()

	plan, organization, err := k.planReset(ctx, number, grantID)
	if err != nil {
		return ResetSpent{}, err
	}
	key, _ := resetKey(plan.Account)
	if plan.countedDown() {
		return k.settleReset(ctx, key, *plan.Pending, quota.ResetAnswer{Outcome: quota.OutcomeAlreadyUsed, Left: &plan.Grant.Left}, ResetSpent{Definite: true}), nil
	}
	if err := confirm(plan); err != nil {
		return ResetSpent{}, err
	}

	// The operator may have taken longer to answer than the token lives, or
	// another process renewed it meanwhile.
	fresh, err := k.readableAccount(ctx, number)
	if err != nil {
		return ResetSpent{}, fmt.Errorf("nothing was sent: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return ResetSpent{}, fmt.Errorf("nothing was sent: %w", err)
	}
	if now, _ := resetKey(fresh); now != key {
		return ResetSpent{}, fmt.Errorf("%w: account %d got another login meanwhile", ErrResetRefused, number)
	}
	spent := ResetSpent{Sent: true, Resent: plan.Pending != nil}
	request := quota.PendingReset{Account: number, GrantID: plan.Grant.ID, RequestID: newRequestID(), SentAt: k.Renewal.Now().UTC(), Left: plan.Grant.Left}
	if plan.Pending != nil {
		request = *plan.Pending
	} else if err := k.ResetStore.Put(ctx, key, request); err != nil {
		return ResetSpent{}, fmt.Errorf("nothing was sent: recording the request: %w", err)
	}
	answer, err := k.Resets.UseReset(ctx, accessTokenIn(fresh.OAuth), quota.ResetRequest{
		OrganizationUUID: organization, GrantID: request.GrantID, RequestID: request.RequestID,
	})
	answer, spent.Definite = readAnswer(answer, err, spent.Resent)

	return k.settleReset(ctx, key, request, answer, spent), nil
}

// planReset reads the account's resets and decides which one a use would
// take, or why none.
func (k *Keyring) planReset(ctx context.Context, number int, grantID string) (ResetPlan, string, error) {
	account, err := k.readableAccount(ctx, number)
	if err != nil {
		return ResetPlan{}, "", err
	}
	key, organization := resetKey(account)
	if key == "" {
		return ResetPlan{}, "", fmt.Errorf("account %d: its stored login does not name its organization, which a reset is asked of; log in to it again with `kyomei add`", number)
	}
	pending, open, err := k.ResetStore.Pending(key)
	if err != nil {
		return ResetPlan{}, "", err
	}
	status, err := k.Resets.Resets(ctx, accessTokenIn(account.OAuth))
	if err != nil {
		return ResetPlan{}, "", fmt.Errorf("account %d: its limit resets could not be read (%s); nothing was used%s", number, quota.FailureCode(err), renewHint(quota.FailureCode(err), number))
	}
	plan := ResetPlan{Account: account, Status: status}
	if open {
		if grantID != "" && grantID != pending.GrantID {
			return ResetPlan{}, "", fmt.Errorf("%w: account %d has a request for %s without an answer yet; settle it first with `kyomei resets use %d`", ErrResetRefused, number, pending.GrantID, number)
		}
		plan.Pending = &pending
		if plan.Grant, plan.Listed = status.Grant(pending.GrantID); !plan.Listed {
			plan.Grant.ID = pending.GrantID
		}

		return plan, organization, nil
	}
	plan.Grant, err = chooseGrant(status, grantID, k.Renewal.Now())
	if err != nil {
		return ResetPlan{}, "", fmt.Errorf("account %d: %w", number, err)
	}
	plan.Listed = true

	return plan, organization, nil
}

// chooseGrant is the grant under id when it can be used now, or the only one
// that can when id is empty.
func chooseGrant(status quota.ResetStatus, id string, now time.Time) (quota.ResetGrant, error) {
	if id != "" {
		grant, listed := status.Grant(id)
		switch {
		case !listed && len(status.Grants) == 0:
			return quota.ResetGrant{}, ErrNoResets
		case !listed:
			return quota.ResetGrant{}, fmt.Errorf("it has no limit reset %q; `kyomei resets` lists them", id)
		case status.WhyNot(grant, now) != "":
			return quota.ResetGrant{}, fmt.Errorf("%w: %s cannot be used now: %s", ErrResetRefused, grant.ID, status.Explain(grant, now))
		}

		return grant, nil
	}
	var usable []quota.ResetGrant
	var ids, why []string
	for _, grant := range status.Grants {
		switch {
		case status.WhyNot(grant, now) == "":
			usable, ids = append(usable, grant), append(ids, grant.ID)
		case grant.Left > 0:
			why = append(why, grant.ID+": "+status.Explain(grant, now))
		}
	}
	switch {
	case len(usable) == 1:
		return usable[0], nil
	case len(usable) > 1:
		return quota.ResetGrant{}, fmt.Errorf("it has more than one limit reset usable now; name one: %s", strings.Join(ids, ", "))
	case len(why) > 0:
		return quota.ResetGrant{}, fmt.Errorf("%w: %s", ErrResetRefused, strings.Join(why, "; "))
	default:
		return quota.ResetGrant{}, ErrNoResets
	}
}

// countedDown answers whether the server's own list settles the pending
// request: its grant holds fewer than when it was sent, so a reset of it was
// used -- by that request, or elsewhere since. While the grant still holds
// some, sending the request again could use another: how long the server
// remembers a request id is written nowhere. An emptied grant has none to lose.
func (p ResetPlan) countedDown() bool {
	return p.Pending != nil && p.Listed && p.Grant.Left > 0 && p.Grant.Left < p.Pending.Left
}

// refusals are the HTTP answers that turn a request away before it is looked
// at. Any other failure may have come after.
var refusals = []int{400, 401, 403, 404, 422}

// readAnswer turns what came back into an outcome, and answers whether it is
// definite. A request sent again and turned away says nothing about the first.
func readAnswer(answer quota.ResetAnswer, err error, resent bool) (quota.ResetAnswer, bool) {
	if err == nil {
		return answer, answer.Outcome != quota.OutcomeUnknown
	}
	code := quota.FailureCode(err)
	refused := errors.Is(err, quota.ErrResetNotSent)
	if refused {
		code = "not-sent"
	}
	var status *quota.StatusError
	if errors.As(err, &status) {
		refused = slices.Contains(refusals, status.Status)
	}
	if refused && !resent {
		return quota.ResetAnswer{Outcome: quota.OutcomeRefused, Reason: code}, true
	}

	return quota.ResetAnswer{Outcome: quota.OutcomeUnknown, Reason: code}, false
}

// settleReset records what came of request: the event, the pending record, and
// a usage read when a reset took effect, so the next swap decision sees the
// emptied windows. An interruption from here on must not lose any of it.
func (k *Keyring) settleReset(ctx context.Context, key string, request quota.PendingReset, answer quota.ResetAnswer, spent ResetSpent) ResetSpent {
	ctx = context.WithoutCancel(ctx)
	spent.Account, spent.GrantID, spent.SentAt = request.Account, request.GrantID, request.SentAt
	spent.Outcome, spent.Reason = answer.Outcome, answer.Reason
	spent.Cleared, spent.Left, spent.CooldownUntil = answer.Cleared, answer.Left, answer.CooldownUntil
	k.emit(ctx, observability.EventLimitReset, spent.Account,
		slog.String("outcome", string(spent.Outcome)), slog.String("grant", spent.GrantID))
	if !spent.Definite {
		return spent
	}
	spent.Record = k.ResetStore.Clear(ctx, key, request.RequestID)
	if (spent.Outcome == quota.OutcomeReset || spent.Outcome == quota.OutcomeAlreadyUsed) && k.Quota != nil && k.QuotaStore != nil {
		polled := k.pollOne(ctx, spent.Account)
		spent.Usage = &polled
	}

	return spent
}

// renewHint is what to do about a refused token.
func renewHint(code string, number int) string {
	if code != unauthorized {
		return ""
	}

	return fmt.Sprintf(": the account's token was refused, `kyomei renew %d` gets a new one", number)
}

// newRequestID is a random UUID, the form Claude Code gives its request ids.
func newRequestID() string {
	var b [16]byte
	// Never fails: crypto/rand ends the process rather than answer less.
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

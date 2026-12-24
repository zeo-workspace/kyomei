package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/sensor"
	"github.com/lucascouts/kyomei/internal/vault"
)

// notifyBelow is when a renewal failure that may pass becomes the operator's
// business: the half hour under which no badge is ever issued (I-18). Above
// it the next call -- the timer runs every ten minutes -- may simply succeed.
const notifyBelow = 30 * time.Minute

// noticeEvery is the most often one account is notified: once a day.
const noticeEvery = 24 * time.Hour

// noticeTimeout bounds the whole notice, socket write or notify-send.
const noticeTimeout = 5 * time.Second

// silentNotifier is the desktop with KYOMEI_NO_NOTIFY=1 (tests, CI): every
// notice is dropped, and reported as dropped.
type silentNotifier struct{}

func (silentNotifier) NotifyNeedsLogin(context.Context, platform.LoginNotice) (string, error) {
	return "disabled", nil
}

// notifierFromEnv is the desktop notifier, unless KYOMEI_NO_NOTIFY=1.
func notifierFromEnv(getenv func(string) string) platform.Notifier {
	if getenv("KYOMEI_NO_NOTIFY") == "1" {
		return silentNotifier{}
	}

	return platform.NewDesktopNotifier(getenv)
}

// errNoNotice ends a vault update that has nothing to write.
var errNoNotice = errors.New("no notice due")

// noticeFailures tells the desktop about every account whose renewal failed
// in err and needs the operator: refused for good, or failing with under
// notifyBelow left. At most once per noticeEvery per account.
func (a *app) noticeFailures(ctx context.Context, err error) {
	if _, silent := a.notifier.(silentNotifier); silent {
		// Not even the mark: re-enabling notices must not find a day's wait.
		return
	}
	for _, failed := range failedRenewals(err) {
		a.noticeOne(ctx, failed.Account, "")
	}
}

// noticeOne sends account number's notice, once per noticeEvery. reported is a
// reason the vault cannot know, given only when it knows none of its own.
func (a *app) noticeOne(ctx context.Context, number int, reported string) {
	usage, _ := a.quotaCache().Of(number)
	paused := usage.Paused()
	var notice platform.LoginNotice
	var previous *time.Time
	now := a.now().UTC()
	// The check and the mark are one locked update, so two kyomei processes
	// failing at once -- a deliver and the timer -- send one notice, not two.
	err := a.store.Update(ctx, func(st *vault.State) error {
		account, err := st.Resolve(strconv.Itoa(number))
		if err != nil {
			return err
		}
		reason := a.noticeReason(*account)
		if reason == "" && paused {
			reason = platform.ReasonAccessRefused
		}
		if reason == "" {
			reason = reported
		}
		if reason == "" {
			return errNoNotice
		}
		if account.NotifiedAt != nil && now.Sub(*account.NotifiedAt) < noticeEvery {
			return errNoNotice
		}
		previous = account.NotifiedAt
		account.NotifiedAt = &now
		notice = platform.LoginNotice{Account: account.Number, Alias: account.Alias, Reason: reason}

		return nil
	})
	if errors.Is(err, errNoNotice) {
		return
	}
	if err != nil {
		a.log.Warn("could not record a login notice", slog.Int("account", number), slog.String("error", err.Error()))

		return
	}

	sendCtx, cancel := context.WithTimeout(ctx, noticeTimeout)
	defer cancel()
	via, err := a.notifier.NotifyNeedsLogin(sendCtx, notice)
	if err == nil {
		a.log.Info("login notice sent", slog.Int("account", number), slog.String("reason", notice.Reason), slog.String("via", via))

		return
	}
	a.log.Warn("login notice not delivered", slog.Int("account", number), slog.String("reason", notice.Reason), slog.String("error", err.Error()))
	// Nobody was told, so nothing may wait a day: put the mark back.
	if err := a.store.Update(ctx, func(st *vault.State) error {
		account, err := st.Resolve(strconv.Itoa(number))
		if err != nil {
			return err
		}
		account.NotifiedAt = previous

		return nil
	}); err != nil {
		a.log.Warn("could not clear an undelivered login notice", slog.Int("account", number), slog.String("error", err.Error()))
	}
}

// setupTokenNoticeBelow is when a long-lived account's expiry becomes the operator's business: a
// month leaves time to mint and add a new token without a day's gap.
const setupTokenNoticeBelow = 30 * 24 * time.Hour

// noticeReason says why account needs the operator, or "" when it does not.
func (a *app) noticeReason(account vault.Account) string {
	if account.Quarantined {
		return platform.ReasonRefused
	}
	if account.LongLived {
		left, err := a.keyring.Renewal.Remaining(account.OAuth)
		if err == nil && left < setupTokenNoticeBelow {
			return platform.ReasonSetupTokenExpiring
		}

		return ""
	}
	if account.ConsecutiveFailures > 0 {
		left, err := a.keyring.Renewal.Remaining(account.OAuth)
		if err != nil || left < notifyBelow {
			return platform.ReasonRenewalFailing
		}
	}
	if until, known := loginExpiry(account); known && account.ExportedAt == nil && until.Sub(a.now()) < loginNoticeBelow {
		return platform.ReasonLoginExpiring
	}

	return ""
}

// loginNoticeBelow is Claude Code's own threshold for the same warning, which
// it gives only for the account a session is using (briefing 08 §2).
const loginNoticeBelow = 3 * 24 * time.Hour

// loginExpiry is when account's login ends, and whether that is known: the
// credential has to say it, and a renewal that worked after that date proves
// the date wrong.
func loginExpiry(account vault.Account) (time.Time, bool) {
	millis := credential.LoginExpiryMillis(account.OAuth)
	if millis == 0 || !account.HasRefreshToken() || account.Quarantined {
		return time.Time{}, false
	}
	until := time.UnixMilli(millis)
	if account.LastRenewedAt != nil && account.LastRenewedAt.After(until) {
		return time.Time{}, false
	}

	return until, true
}

// noticePausedAccounts tells the desktop about every account kyomei stopped
// choosing because its login is refused, whichever process found that out.
func (a *app) noticePausedAccounts(ctx context.Context) {
	if _, silent := a.notifier.(silentNotifier); silent {
		return
	}
	state, err := a.store.Read()
	if err != nil {
		return
	}
	cache := a.quotaCache()
	for _, account := range state.Accounts {
		if usage, _ := cache.Of(account.Number); usage.Paused() && account.ExportedAt == nil {
			a.noticeOne(ctx, account.Number, "")
		}
	}
}

// noticeSessionFailures tells the desktop about an account Claude Code reports
// as one only its owner can repair: on hold, unpaid, or barred by its
// organization. It pauses nothing: a jailed session can write such a report.
func (a *app) noticeSessionFailures(ctx context.Context, failures []coordinator.SessionFailure) {
	if _, silent := a.notifier.(silentNotifier); silent {
		return
	}
	for _, f := range failures {
		if sensor.NeedsHuman(f.Kind) {
			a.noticeOne(ctx, f.Account, platform.ReasonAccountBlocked)
		}
	}
}

// noticeExpiringLogins tells the desktop about every long-lived account in its last month and
// every login in its last three days, once a day each (noticeOne keeps the count). The timer
// calls it: nothing else would, for an account no folder uses.
func (a *app) noticeExpiringLogins(ctx context.Context) {
	if _, silent := a.notifier.(silentNotifier); silent {
		return
	}
	state, err := a.store.Read()
	if err != nil {
		return
	}
	for _, account := range state.Accounts {
		switch a.noticeReason(account) {
		case platform.ReasonSetupTokenExpiring, platform.ReasonLoginExpiring:
			a.noticeOne(ctx, account.Number, "")
		}
	}
}

// failedRenewals collects the failed renewals in err, one per account,
// through errors.Join trees and multiple-%w wraps alike: `redeliver` can fail
// for several accounts in one run.
func failedRenewals(err error) []*refresh.FailedRenewal {
	var found []*refresh.FailedRenewal
	seen := map[int]bool{}
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if failed, ok := e.(*refresh.FailedRenewal); ok {
			if !seen[failed.Account] {
				seen[failed.Account] = true
				found = append(found, failed)
			}

			return
		}
		switch wrapped := e.(type) {
		case interface{ Unwrap() []error }:
			for _, inner := range wrapped.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(wrapped.Unwrap())
		}
	}
	walk(err)

	return found
}

// printNeedsLogin answers `deliver --json` when the account needs a fresh
// login: a machine-readable error on stdout, beside the usual exit 3, so a
// caller can offer the login instead of parsing stderr.
func (a *app) printNeedsLogin(err error) {
	if !errors.Is(err, refresh.ErrQuarantined) {
		return
	}
	var failed *refresh.FailedRenewal
	if !errors.As(err, &failed) {
		return
	}
	type needsLogin struct {
		Code    string `json:"code"`
		Account int    `json:"account"`
	}
	if werr := writeJSON(a.stdout, struct {
		SchemaVersion int        `json:"schemaVersion"`
		Error         needsLogin `json:"error"`
	}{schemaVersion, needsLogin{Code: "needs-login", Account: failed.Account}}); werr != nil {
		fmt.Fprintln(a.stderr, "kyomei: writing the needs-login answer:", werr)
	}
}

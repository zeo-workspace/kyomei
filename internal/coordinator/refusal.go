package coordinator

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/quota"
)

// unauthorized is the one answer that says an account's login is refused. A
// 403 may be a missing scope, a region or a block, so it only counts as a
// failed read (ROADMAP 4.1).
const unauthorized = "http-401"

// beyondAnyToken is a life no access token has left: asking for it renews.
const beyondAnyToken = 24 * time.Hour

// confirmRefusal decides what a 401 on accessToken means. Every renewal
// revokes the token before it, so one 401 is ordinary: another process may
// have renewed in between. It answers the reading of the account's
// current token when there is one, with that read's error, and refused only when
// a token just renewed -- or one that cannot be renewed -- is refused as well.
//
// An account already paused is not renewed again for each read: the next read
// that succeeds resumes it.
func (k *Keyring) confirmRefusal(ctx context.Context, number int, accessToken string, readErr error) (quota.Reading, bool, error) {
	ref := strconv.Itoa(number)
	if current := k.accessTokenOf(ref); current != "" && current != accessToken {
		reading, err := k.Quota.Read(ctx, current)
		if quota.FailureCode(err) != unauthorized {
			return reading, false, err
		}
		readErr = err
	}
	if cache, err := k.QuotaStore.Read(); err == nil {
		if usage, _ := cache.Of(number); usage.Paused() {
			return quota.Reading{}, true, readErr
		}
	}

	account, err := k.Renewal.EnsureFresh(ctx, ref, beyondAnyToken)
	switch {
	case errors.Is(err, credential.ErrNoRefreshToken):
		return quota.Reading{}, true, readErr
	case err != nil:
		// The network, or a refresh token refused for good: the renewal
		// records that one itself (quarantine). Neither confirms anything here.
		return quota.Reading{}, false, readErr
	}
	// The account's other folders still hold the token this renewal replaced.
	_, _ = k.redeliverAccount(ctx, number, "")
	reading, err := k.Quota.Read(ctx, accessTokenIn(account.OAuth))

	return reading, quota.FailureCode(err) == unauthorized, err
}

// noteRefusal logs an account going out of the rotation, or coming back.
func (k *Keyring) noteRefusal(ctx context.Context, number int, before, after bool) {
	switch {
	case after && !before:
		k.emit(ctx, observability.EventAccountPaused, number, slog.String("reason", unauthorized))
	case before && !after:
		k.emit(ctx, observability.EventAccountResumed, number)
	}
}

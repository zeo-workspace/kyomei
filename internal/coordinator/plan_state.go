package coordinator

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/quota"
)

// readPlan asks whether account number's plan still works, when its turn has
// come (quota.ClaimPlanRead). Nothing it meets is the poll's failure: without
// an answer, what was known before still holds.
func (k *Keyring) readPlan(ctx context.Context, number int) {
	if k.Plans == nil {
		return
	}
	// The vault's token now: the usage read may have renewed it.
	accessToken := k.accessTokenOf(strconv.Itoa(number))
	if accessToken == "" {
		return
	}
	mine := false
	if err := k.QuotaStore.Update(ctx, func(c *quota.Cache) error {
		mine = c.ClaimPlanRead(number, k.Renewal.Now())

		return nil
	}); err != nil || !mine {
		return
	}

	status, err := k.Plans.ReadPlan(ctx, accessToken)
	// The code and no more: an error's text is not kyomei's (I-9).
	k.emit(ctx, observability.EventPoll, number, slog.String("read", "plan"), slog.String("outcome", outcomeOf(err)))
	if err != nil {
		return
	}
	var before, after quota.AccountUsage
	if err := k.QuotaStore.Update(ctx, func(c *quota.Cache) error {
		before, _ = c.Of(number)
		c.RecordPlan(number, status, k.Renewal.Now())
		after, _ = c.Of(number)

		return nil
	}); err != nil {
		return
	}
	switch was, is := before.Plan.Ended(), after.Plan.Ended(); {
	case is && !was:
		k.emit(ctx, observability.EventPlanEnded, number, slog.String("status", status))
	case was && !is:
		k.emit(ctx, observability.EventPlanResumed, number, slog.String("status", status))
	}
}

func outcomeOf(err error) string {
	if err != nil {
		return quota.FailureCode(err)
	}

	return "read"
}

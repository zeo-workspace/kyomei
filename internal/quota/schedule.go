package quota

import (
	"errors"
	"time"
)

// The read cadence per account, AIMD-shaped. The endpoint allows about 30
// reads an hour per identity (claude-swap's measurement); the base keeps one
// machine at 12, and the floor at 20 -- while a window is hot, when a swap
// decision is near -- leaving room for a manual --refresh.
//
// InUseInterval is the wait for an account a running Claude Code uses: since
// 2026-12-03 the ACP adapter reads its usage bars from kyomei's cache instead
// of the endpoint, so kyomei keeps that cache fresh. It was 2 min for the
// floor before; at 30 an hour it left nothing for anyone else.
const (
	BaseInterval  = 5 * time.Minute
	MinInterval   = 3 * time.Minute
	InUseInterval = 3 * time.Minute
	MaxInterval   = 30 * time.Minute
)

// HotPercent is the use past which a window is read faster.
const HotPercent = 70.0

// NextInterval is how long to wait before reading an account again, after a
// read that gave reading or failed with err, prev being the wait used before.
//
//   - a 429 doubles the wait (at least the server's Retry-After), up to the ceiling;
//   - any other failure doubles it too: a broken endpoint is not polled harder;
//   - a hot window halves it, down to the floor;
//   - otherwise it comes back toward the base by halves.
func NextInterval(prev time.Duration, reading Reading, err error) time.Duration {
	if prev <= 0 {
		prev = BaseInterval
	}
	if err != nil {
		next := min(2*prev, MaxInterval)
		var limited *RateLimitedError
		if errors.As(err, &limited) && limited.RetryAfter > next {
			next = limited.RetryAfter
		}

		return next
	}
	if hot(reading) {
		return max(prev/2, MinInterval)
	}
	if prev > BaseInterval {
		return max(prev/2, BaseInterval)
	}

	return BaseInterval
}

func hot(r Reading) bool {
	for _, w := range r.Windows {
		if w.Percent >= HotPercent {
			return true
		}
	}

	return false
}

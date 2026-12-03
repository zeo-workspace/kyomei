package quota

import (
	"errors"
	"time"
)

// The read cadence per account, AIMD-shaped. The endpoint allows about 30
// reads an hour per account and client; the base keeps one machine at 12, and
// the floor at 30 only while a window is hot -- when a swap decision is near.
const (
	BaseInterval = 5 * time.Minute
	MinInterval  = 2 * time.Minute
	MaxInterval  = 30 * time.Minute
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

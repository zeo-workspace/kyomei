package coordinator

import (
	"sync"
	"time"
)

// joinLimiter allows a burst of joinBurst join requests, refilled one every
// joinEvery: an unauthenticated endpoint must not be a way to make the vault
// rewrite itself in a loop.
type joinLimiter struct {
	mu     sync.Mutex
	tokens float64
	at     time.Time
}

const (
	joinBurst = 10
	joinEvery = 6 * time.Second
)

func (l *joinLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.at.IsZero() {
		l.tokens, l.at = joinBurst, now
	}
	l.tokens = min(joinBurst, l.tokens+now.Sub(l.at).Seconds()/joinEvery.Seconds())
	l.at = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--

	return true
}

package logging

import (
	"sync"
	"time"
)

// RateLimiter limits the number of log lines emitted in any consecutive 1-second
// window (sliding window, so a fixed window cannot let through 2x max at the
// boundary); excess lines are suppressed and counted, and the caller can merge
// the suppressed count into a single summary line the next time output is
// allowed.
type RateLimiter struct {
	max int
	now func() time.Time
	mu  sync.Mutex
	// allowed holds the timestamps allowed within the last second.
	allowed []time.Time
	sup     int64
}

// NewRateLimiter creates a rate limiter; perSecond <= 0 means unlimited.
func NewRateLimiter(perSecond int) *RateLimiter {
	if perSecond < 0 {
		perSecond = 0
	}
	return &RateLimiter{max: perSecond, now: time.Now}
}

// Allow reports whether a log line may be emitted now. A rejection increments
// the suppressed count.
func (l *RateLimiter) Allow() bool {
	if l == nil || l.max <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()

	// Drop entries that slid out of the 1-second window.
	drop := 0
	for drop < len(l.allowed) && now.Sub(l.allowed[drop]) >= time.Second {
		drop++
	}
	l.allowed = l.allowed[drop:]

	if len(l.allowed) < l.max {
		l.allowed = append(l.allowed, now)
		return true
	}
	l.sup++
	return false
}

// TakeSuppressed returns and resets the suppressed count.
func (l *RateLimiter) TakeSuppressed() int64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.sup
	l.sup = 0
	return n
}

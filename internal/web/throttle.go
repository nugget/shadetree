package web

import (
	"strings"
	"sync"
	"time"

	"github.com/nugget/shadetree/internal/account"
)

// limiter allows each key a burst of attempts, then one more per interval,
// so guessing a password is slow without locking anyone out for long. It
// forgets a key once its burst has refilled, so it holds only recent keys.
// It is safe for concurrent use.
type limiter struct {
	burst    int
	interval time.Duration
	now      func() time.Time

	mu sync.Mutex
	// next holds, per key, when its burst will have refilled: the
	// generic cell rate algorithm's theoretical arrival time.
	next map[string]time.Time
}

// sweepAt is how many keys a limiter holds before it looks for ones to
// forget.
const sweepAt = 1024

func newLimiter(burst int, interval time.Duration, now func() time.Time) *limiter {
	return &limiter{burst: burst, interval: interval, now: now, next: map[string]time.Time{}}
}

// allow reports whether key may try again now, and counts the try if so.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.next) >= sweepAt {
		for k, at := range l.next {
			if !at.After(now) {
				delete(l.next, k)
			}
		}
	}
	at := l.next[key]
	if at.Before(now) {
		at = now
	}
	if at.Sub(now) > time.Duration(l.burst-1)*l.interval {
		return false
	}
	l.next[key] = at.Add(l.interval)
	return true
}

// signInLimits throttle sign-in attempts per client address and per
// account. Behind a proxy every attempt shares the proxy's address, so the
// address limit is the looser one.
type signInLimits struct {
	address, account *limiter
}

func newSignInLimits(now func() time.Time) signInLimits {
	return signInLimits{address: newLimiter(30, 5*time.Second, now), account: newLimiter(10, time.Minute, now)}
}

// allow counts an attempt from address to sign in as username, and returns
// "" when it may go ahead or the name of the limit it reached. A refused
// address counts nothing against the username, so a flood of made-up names
// can't fill the account limiter.
func (s signInLimits) allow(address, username string) string {
	if !s.address.allow(address) {
		return "address"
	}
	if !s.account.allow(accountKey(username)) {
		return "account"
	}
	return ""
}

// tooLong is the account key that every name too long to be a username
// shares. A NUL can't start a username, so no account's key is this one.
const tooLong = "\x00too long"

// accountKey is the account limiter's key for username. It is a copy, since
// a form value can be a slice of the whole request body, which the limiter
// would otherwise keep alive; and a name too long to be a username shares
// one key, so a stream of long made-up names holds little memory.
func accountKey(username string) string {
	if len(username) > account.MaxUsernameLength {
		return tooLong
	}
	return strings.Clone(username)
}

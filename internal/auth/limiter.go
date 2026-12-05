package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// Login rate limiting parameters: after a burst of consecutive failures the
// single admin account is locked, and every further failure doubles the lock
// duration up to the cap. A successful login resets the counter.
const (
	DefaultMaxFailures = 5
	DefaultBaseLockout = time.Minute
	DefaultMaxLockout  = 15 * time.Minute
)

// Limiter tracks consecutive failed logins for the single admin account. It is
// process-local: restarting the service clears the lock, which is acceptable
// because Argon2id makes each guess expensive on its own.
type Limiter struct {
	mu          sync.Mutex
	now         func() time.Time
	maxFailures int
	baseLockout time.Duration
	maxLockout  time.Duration
	failures    int
	lockedUntil time.Time
}

// NewLimiter returns a limiter with the default policy.
func NewLimiter() *Limiter { return newLimiter(nil) }

func newLimiter(now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		now:         now,
		maxFailures: DefaultMaxFailures,
		baseLockout: DefaultBaseLockout,
		maxLockout:  DefaultMaxLockout,
	}
}

// allow reports whether a login attempt may proceed. When the account is
// locked, retryAfter is the remaining lock duration.
func (l *Limiter) allow() (retryAfter time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Before(l.lockedUntil) {
		return l.lockedUntil.Sub(now), false
	}
	return 0, true
}

// recordFailure counts one failed attempt and starts or extends the lock once
// the failure threshold is reached.
func (l *Limiter) recordFailure() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures++
	if l.failures < l.maxFailures {
		return
	}
	lock := l.baseLockout
	for i := l.maxFailures; i < l.failures; i++ {
		lock *= 2
		if lock >= l.maxLockout {
			lock = l.maxLockout
			break
		}
	}
	l.lockedUntil = l.now().Add(lock)
}

// recordSuccess clears the failure counter and any lock.
func (l *Limiter) recordSuccess() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures = 0
	l.lockedUntil = time.Time{}
}

// newSecret returns n cryptographically random bytes encoded as unpadded
// base64url, suitable for cookie values and CSRF tokens.
func newSecret(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("auth: secret length must be positive")
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// NewToken generates a random opaque token (session cookie value, CSRF token or
// the instance-wide subscription token).
func NewToken() (string, error) { return newSecret(32) }

// newSessionID generates a random public session identifier.
func newSessionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate session id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

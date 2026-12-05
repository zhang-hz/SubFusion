package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// SessionCookieName is the admin session cookie. It is HttpOnly, Secure and
// SameSite=Lax, and never used by subscription or provider endpoints.
const SessionCookieName = "subfusion_session"

var (
	// ErrNoAdmin reports a login before the admin password was initialized.
	ErrNoAdmin = errors.New("auth: admin account is not initialized")
	// ErrUnauthenticated reports a missing or unknown session token.
	ErrUnauthenticated = errors.New("auth: session is not valid")
	// ErrSessionExpired reports a session past its expiry. The row is removed.
	ErrSessionExpired = errors.New("auth: session expired")
	// ErrCSRF reports a missing or mismatched CSRF token.
	ErrCSRF = errors.New("auth: csrf token mismatch")
)

// RateLimitError reports a login attempt rejected by the failure limiter. The
// HTTP layer maps it to 429 with Retry-After.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("auth: too many failed login attempts, retry after %s", e.RetryAfter.Round(time.Second))
}

// Session is the credential material returned to the HTTP layer. Token is the
// raw cookie value and is only populated by Login; the database stores just its
// hash. CSRFToken is bound to the session and required on mutating requests.
type Session struct {
	ID        string
	Token     string
	CSRFToken string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Options customize Auth. Zero values select production defaults.
type Options struct {
	// Now overrides the clock (tests).
	Now func() time.Time
	// Params overrides the Argon2id parameters used when hashing new passwords.
	Params Params
}

// Auth owns password verification, session issuance/verification, CSRF checks
// and the login rate limiter. Subscription token validation is a separate
// credential domain and does not go through Auth.
type Auth struct {
	db      *store.DB
	limiter *Limiter
	now     func() time.Time
	params  Params
}

// New returns an Auth backed by db.
func New(db *store.DB) *Auth { return newAuth(db, Options{}) }

func newAuth(db *store.DB, opts Options) *Auth {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	params := opts.Params
	if params == (Params{}) {
		params = DefaultParams()
	}
	return &Auth{db: db, limiter: newLimiter(now), now: now, params: params}
}

// Login verifies the admin password and creates a session. Session lifetime
// comes from the current session_ttl_seconds setting, so setting changes take
// effect on the next login. Expired sessions are removed opportunistically.
func (a *Auth) Login(ctx context.Context, password string) (Session, error) {
	if retryAfter, ok := a.limiter.allow(); !ok {
		return Session{}, &RateLimitError{RetryAfter: retryAfter}
	}
	hash, err := a.db.GetAdminPasswordHash(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return Session{}, ErrNoAdmin
	}
	if err != nil {
		return Session{}, fmt.Errorf("auth: read admin password: %w", err)
	}
	valid, err := Verify(hash, password)
	if err != nil {
		return Session{}, fmt.Errorf("auth: verify admin password: %w", err)
	}
	if !valid {
		a.limiter.recordFailure()
		return Session{}, ErrInvalidCredentials
	}

	settings, err := a.db.GetSettings(ctx)
	if err != nil {
		return Session{}, fmt.Errorf("auth: read session ttl: %w", err)
	}
	now := a.now().UTC().Truncate(time.Second)
	if err := a.db.DeleteExpiredSessions(ctx, now); err != nil {
		return Session{}, fmt.Errorf("auth: clean expired sessions: %w", err)
	}
	token, err := NewToken()
	if err != nil {
		return Session{}, err
	}
	csrf, err := NewToken()
	if err != nil {
		return Session{}, err
	}
	id, err := newSessionID()
	if err != nil {
		return Session{}, err
	}
	expires := now.Add(time.Duration(settings.SessionTTLSeconds) * time.Second)
	if err := a.db.CreateSession(ctx, domain.Session{
		ID:        id,
		TokenHash: tokenHash(token),
		CSRFToken: csrf,
		CreatedAt: now,
		ExpiresAt: expires,
	}); err != nil {
		return Session{}, fmt.Errorf("auth: create session: %w", err)
	}
	a.limiter.recordSuccess()
	return Session{ID: id, Token: token, CSRFToken: csrf, CreatedAt: now, ExpiresAt: expires}, nil
}

// Verify resolves a raw session cookie token to a session. Expired sessions are
// deleted and reported as ErrSessionExpired.
func (a *Auth) Verify(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrUnauthenticated
	}
	session, err := a.db.GetSessionByTokenHash(ctx, tokenHash(token))
	if errors.Is(err, store.ErrNotFound) {
		return Session{}, ErrUnauthenticated
	}
	if err != nil {
		return Session{}, fmt.Errorf("auth: read session: %w", err)
	}
	now := a.now().UTC()
	if !session.ExpiresAt.After(now) {
		if deleteErr := a.db.DeleteSession(ctx, session.ID); deleteErr != nil {
			return Session{}, errors.Join(ErrSessionExpired, fmt.Errorf("auth: delete expired session: %w", deleteErr))
		}
		return Session{}, ErrSessionExpired
	}
	return Session{
		ID:        session.ID,
		CSRFToken: session.CSRFToken,
		CreatedAt: session.CreatedAt,
		ExpiresAt: session.ExpiresAt,
	}, nil
}

// VerifyCSRF verifies the session and then compares the supplied CSRF token in
// constant time. Mutating admin requests use this instead of Verify.
func (a *Auth) VerifyCSRF(ctx context.Context, token, csrfToken string) (Session, error) {
	session, err := a.Verify(ctx, token)
	if err != nil {
		return Session{}, err
	}
	if subtle.ConstantTimeCompare([]byte(session.CSRFToken), []byte(csrfToken)) != 1 {
		return Session{}, ErrCSRF
	}
	return session, nil
}

// Logout removes the session owning token. Logging out an already invalid token
// is not an error.
func (a *Auth) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if err := a.db.DeleteSessionByTokenHash(ctx, tokenHash(token)); err != nil {
		return fmt.Errorf("auth: delete session: %w", err)
	}
	return nil
}

// ChangePassword verifies the current password, enforces the password policy,
// stores the new Argon2id hash and invalidates every existing session.
func (a *Auth) ChangePassword(ctx context.Context, current, next string) error {
	hash, err := a.db.GetAdminPasswordHash(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNoAdmin
	}
	if err != nil {
		return fmt.Errorf("auth: read admin password: %w", err)
	}
	valid, err := Verify(hash, current)
	if err != nil {
		return fmt.Errorf("auth: verify current password: %w", err)
	}
	if !valid {
		return ErrInvalidCredentials
	}
	if err := validateNewPassword(next); err != nil {
		return err
	}
	newHash, err := a.params.Hash(next)
	if err != nil {
		return fmt.Errorf("auth: hash new password: %w", err)
	}
	if err := a.db.SetAdminPasswordHash(ctx, newHash); err != nil {
		return fmt.Errorf("auth: store new password: %w", err)
	}
	if err := a.db.DeleteAllSessions(ctx); err != nil {
		return fmt.Errorf("auth: password changed but session invalidation failed: %w", err)
	}
	return nil
}

// tokenHash derives the stored session token form: a hex SHA-256 digest, so a
// database leak does not expose usable cookie values.
func tokenHash(token string) string { return domain.HashContent([]byte(token)) }

// NewSessionCookie returns the admin session cookie with the documented
// attributes: HttpOnly, Secure, SameSite=Lax, path-scoped to the instance.
func NewSessionCookie(token string, expires time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
}

// ClearSessionCookie returns a cookie that removes the session cookie.
func ClearSessionCookie() *http.Cookie {
	cookie := NewSessionCookie("", time.Unix(1, 0))
	cookie.MaxAge = -1
	return cookie
}

// SessionToken extracts the raw session token from a request cookie.
func SessionToken(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return "", false
	}
	return cookie.Value, true
}

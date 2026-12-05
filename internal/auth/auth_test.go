package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"subfusion/internal/store"
)

const testPassword = "correct horse battery staple"

// testParams keeps Argon2id cheap so auth tests stay fast; production defaults
// are exercised by TestPasswordHashVerify.
func testParams() Params {
	return Params{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
}

type authFixture struct {
	auth    *Auth
	db      *store.DB
	now     time.Time
	advance func(time.Duration)
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	fixture := &authFixture{db: db, now: time.Now().UTC().Truncate(time.Second)}
	fixture.auth = newAuth(db, Options{
		Now:    func() time.Time { return fixture.now },
		Params: testParams(),
	})
	fixture.advance = func(d time.Duration) { fixture.now = fixture.now.Add(d) }
	return fixture
}

func (f *authFixture) setAdminPassword(t *testing.T, password string) {
	t.Helper()
	hash, err := f.auth.params.Hash(password)
	if err != nil {
		t.Fatalf("hash admin password: %v", err)
	}
	if err := f.db.SetAdminPasswordHash(context.Background(), hash); err != nil {
		t.Fatalf("store admin password: %v", err)
	}
}

func TestPasswordHashVerify(t *testing.T) {
	encoded, err := DefaultParams().Hash(testPassword)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected hash encoding: %q", encoded)
	}
	ok, err := Verify(encoded, testPassword)
	if err != nil || !ok {
		t.Fatalf("Verify(correct) = %v, %v", ok, err)
	}
	if ok, err := Verify(encoded, "wrong password"); err != nil || ok {
		t.Fatalf("Verify(wrong) = %v, %v", ok, err)
	}

	// A fresh random salt per hash keeps identical passwords distinguishable.
	other, err := DefaultParams().Hash(testPassword)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if other == encoded {
		t.Fatalf("two hashes of the same password are identical")
	}
	if ok, err := Verify(other, testPassword); err != nil || !ok {
		t.Fatalf("Verify(other hash) = %v, %v", ok, err)
	}

	for _, malformed := range []string{
		"",
		"plain-text",
		"$argon2i$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=bad,t=3,p=2$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=3,p=2$!!!$aGFzaA",
	} {
		if _, err := Verify(malformed, testPassword); !errors.Is(err, ErrInvalidHash) {
			t.Errorf("Verify(%q) = %v, want ErrInvalidHash", malformed, err)
		}
	}
}

func TestPasswordPolicy(t *testing.T) {
	if err := validateNewPassword(strings.Repeat("a", MinPasswordLength)); err != nil {
		t.Fatalf("length %d rejected: %v", MinPasswordLength, err)
	}
	if err := validateNewPassword(strings.Repeat("a", MinPasswordLength-1)); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password = %v, want ErrWeakPassword", err)
	}
	// Runes, not bytes, decide the length.
	if err := validateNewPassword(strings.Repeat("密", MinPasswordLength)); err != nil {
		t.Fatalf("multibyte password rejected: %v", err)
	}
}

func TestLimiterPolicy(t *testing.T) {
	var now time.Time = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newLimiter(func() time.Time { return now })

	if retry, ok := limiter.allow(); !ok || retry != 0 {
		t.Fatalf("initial allow = %v, %v", retry, ok)
	}
	for i := 0; i < DefaultMaxFailures-1; i++ {
		limiter.recordFailure()
	}
	if _, ok := limiter.allow(); !ok {
		t.Fatalf("locked before reaching the failure threshold")
	}
	limiter.recordFailure() // threshold reached
	retry, ok := limiter.allow()
	if ok || retry != DefaultBaseLockout {
		t.Fatalf("allow after threshold = %v, %v; want locked for %v", retry, ok, DefaultBaseLockout)
	}
	now = now.Add(DefaultBaseLockout / 2)
	if retry, ok := limiter.allow(); ok || retry != DefaultBaseLockout/2 {
		t.Fatalf("remaining lock = %v, %v", retry, ok)
	}
	now = now.Add(DefaultBaseLockout/2 + time.Second)
	if _, ok := limiter.allow(); !ok {
		t.Fatalf("still locked after the base lockout elapsed")
	}
	limiter.recordFailure() // first failure after the lock doubles it
	if _, ok := limiter.allow(); ok {
		t.Fatalf("second lock not applied")
	}
	now = now.Add(2*DefaultBaseLockout + time.Second)
	if _, ok := limiter.allow(); !ok {
		t.Fatalf("doubled lockout did not expire")
	}
	limiter.recordSuccess()
	limiter.recordFailure()
	if _, ok := limiter.allow(); !ok {
		t.Fatalf("success did not reset the failure counter")
	}
}

func TestLoginSessionLifecycle(t *testing.T) {
	fx := newAuthFixture(t)
	ctx := context.Background()

	if _, err := fx.auth.Login(ctx, testPassword); !errors.Is(err, ErrNoAdmin) {
		t.Fatalf("Login before admin init = %v, want ErrNoAdmin", err)
	}
	fx.setAdminPassword(t, testPassword)

	if _, err := fx.auth.Login(ctx, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login(wrong) = %v, want ErrInvalidCredentials", err)
	}
	session, err := fx.auth.Login(ctx, testPassword)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if session.Token == "" || session.CSRFToken == "" || session.ID == "" {
		t.Fatalf("incomplete session: %+v", session)
	}
	if got := session.ExpiresAt.Sub(fx.now); got != 86400*time.Second {
		t.Fatalf("session ttl = %v, want 24h", got)
	}

	// The database stores only the token hash.
	if _, err := fx.db.GetSessionByTokenHash(ctx, session.Token); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("raw token found in session storage: %v", err)
	}
	if _, err := fx.db.GetSessionByTokenHash(ctx, tokenHash(session.Token)); err != nil {
		t.Fatalf("hashed token not stored: %v", err)
	}

	verified, err := fx.auth.Verify(ctx, session.Token)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if verified.ID != session.ID || verified.CSRFToken != session.CSRFToken || verified.Token != "" {
		t.Fatalf("verified session mismatch: %+v", verified)
	}
	for _, token := range []string{"", "bogus", session.CSRFToken} {
		if _, err := fx.auth.Verify(ctx, token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("Verify(%q) = %v, want ErrUnauthenticated", token, err)
		}
	}
	if _, err := fx.auth.VerifyCSRF(ctx, session.Token, session.CSRFToken); err != nil {
		t.Fatalf("VerifyCSRF(correct): %v", err)
	}
	if _, err := fx.auth.VerifyCSRF(ctx, session.Token, "wrong"); !errors.Is(err, ErrCSRF) {
		t.Fatalf("VerifyCSRF(wrong) = %v, want ErrCSRF", err)
	}

	// Expiry deletes the row.
	fx.advance(86401 * time.Second)
	if _, err := fx.auth.Verify(ctx, session.Token); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expired Verify = %v, want ErrSessionExpired", err)
	}
	if _, err := fx.db.GetSessionByTokenHash(ctx, tokenHash(session.Token)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session row was not deleted: %v", err)
	}
}

func TestLoginCleansExpiredSessions(t *testing.T) {
	fx := newAuthFixture(t)
	ctx := context.Background()
	fx.setAdminPassword(t, testPassword)

	first, err := fx.auth.Login(ctx, testPassword)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	fx.advance(86401 * time.Second)
	second, err := fx.auth.Login(ctx, testPassword)
	if err != nil {
		t.Fatalf("Login after expiry: %v", err)
	}
	if _, err := fx.db.GetSessionByTokenHash(ctx, tokenHash(first.Token)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session not cleaned during login: %v", err)
	}
	if _, err := fx.auth.Verify(ctx, second.Token); err != nil {
		t.Fatalf("fresh session invalid: %v", err)
	}
}

func TestLoginRateLimit(t *testing.T) {
	fx := newAuthFixture(t)
	ctx := context.Background()
	fx.setAdminPassword(t, testPassword)

	for i := 0; i < DefaultMaxFailures; i++ {
		if _, err := fx.auth.Login(ctx, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d = %v, want ErrInvalidCredentials", i+1, err)
		}
	}
	_, err := fx.auth.Login(ctx, testPassword)
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter <= 0 {
		t.Fatalf("locked Login = %v, want RateLimitError", err)
	}
	fx.advance(DefaultBaseLockout + time.Second)
	if _, err := fx.auth.Login(ctx, testPassword); err != nil {
		t.Fatalf("Login after lockout: %v", err)
	}
}

func TestLoginUsesCurrentSessionTTLSetting(t *testing.T) {
	fx := newAuthFixture(t)
	ctx := context.Background()
	fx.setAdminPassword(t, testPassword)

	settings, err := fx.db.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	settings.SessionTTLSeconds = 60
	if err := fx.db.PutSettings(ctx, settings); err != nil {
		t.Fatalf("PutSettings: %v", err)
	}
	session, err := fx.auth.Login(ctx, testPassword)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if got := session.ExpiresAt.Sub(fx.now); got != time.Minute {
		t.Fatalf("session ttl = %v, want 1m", got)
	}
	fx.advance(61 * time.Second)
	if _, err := fx.auth.Verify(ctx, session.Token); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("Verify after ttl = %v, want ErrSessionExpired", err)
	}
}

func TestLogout(t *testing.T) {
	fx := newAuthFixture(t)
	ctx := context.Background()
	fx.setAdminPassword(t, testPassword)
	session, err := fx.auth.Login(ctx, testPassword)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := fx.auth.Logout(ctx, session.Token); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := fx.auth.Verify(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("Verify after logout = %v, want ErrUnauthenticated", err)
	}
	if err := fx.auth.Logout(ctx, "unknown-token"); err != nil {
		t.Fatalf("Logout(unknown) = %v, want nil", err)
	}
}

func TestChangePassword(t *testing.T) {
	fx := newAuthFixture(t)
	ctx := context.Background()

	if err := fx.auth.ChangePassword(ctx, "x", "y"); !errors.Is(err, ErrNoAdmin) {
		t.Fatalf("ChangePassword before init = %v, want ErrNoAdmin", err)
	}
	fx.setAdminPassword(t, testPassword)
	session, err := fx.auth.Login(ctx, testPassword)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if err := fx.auth.ChangePassword(ctx, "wrong", "next password 123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("ChangePassword(wrong current) = %v, want ErrInvalidCredentials", err)
	}
	if err := fx.auth.ChangePassword(ctx, testPassword, "short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("ChangePassword(weak) = %v, want ErrWeakPassword", err)
	}

	const next = "next correct horse battery"
	if err := fx.auth.ChangePassword(ctx, testPassword, next); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if _, err := fx.auth.Login(ctx, testPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password still accepted: %v", err)
	}
	// All sessions are invalidated, including the current one.
	if _, err := fx.auth.Verify(ctx, session.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("session survived password change: %v", err)
	}
	if _, err := fx.auth.Login(ctx, next); err != nil {
		t.Fatalf("new password rejected: %v", err)
	}
}

func TestSessionCookie(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	cookie := NewSessionCookie("token-value", expires)
	if cookie.Name != SessionCookieName || cookie.Value != "token-value" || cookie.Path != "/" {
		t.Fatalf("unexpected cookie identity: %+v", cookie)
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie is missing security attributes: %+v", cookie)
	}
	if !cookie.Expires.Equal(expires) {
		t.Fatalf("cookie expiry = %v, want %v", cookie.Expires, expires)
	}

	clear := ClearSessionCookie()
	if clear.Name != SessionCookieName || clear.Value != "" || clear.MaxAge >= 0 || !clear.HttpOnly || !clear.Secure {
		t.Fatalf("unexpected clear cookie: %+v", clear)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(NewSessionCookie("cookie-token", expires))
	if token, ok := SessionToken(request); !ok || token != "cookie-token" {
		t.Fatalf("SessionToken = %q, %v", token, ok)
	}
	if _, ok := SessionToken(httptest.NewRequest(http.MethodGet, "/", nil)); ok {
		t.Fatalf("SessionToken without cookie reported a token")
	}
}

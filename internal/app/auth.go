package app

import (
	"context"
	"errors"
	"fmt"

	"subfusion/internal/auth"
)

// Login verifies the admin password and creates one session. Rate limiting and
// session issuance stay in the auth package; this wrapper classifies failures
// for the use-case layer.
func (s *Service) Login(ctx context.Context, password string) (auth.Session, error) {
	authService, err := s.authService()
	if err != nil {
		return auth.Session{}, err
	}
	session, err := authService.Login(ctx, password)
	if err != nil {
		return auth.Session{}, Classify(err)
	}
	return session, nil
}

// Logout removes the session owning the raw cookie token. Logging out an
// already invalid token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	authService, err := s.authService()
	if err != nil {
		return err
	}
	if err := authService.Logout(ctx, token); err != nil {
		return fmt.Errorf("app: logout: %w", err)
	}
	return nil
}

// ChangePassword verifies the current password, stores the new hash and
// invalidates every session. A wrong current password is reported as a
// permission failure (HTTP 403), a weak new password as a validation failure.
func (s *Service) ChangePassword(ctx context.Context, current, next string) error {
	authService, err := s.authService()
	if err != nil {
		return err
	}
	err = authService.ChangePassword(ctx, current, next)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, auth.ErrInvalidCredentials):
		return &Failure{Kind: KindForbidden, Code: "AUTH_INVALID", Message: "current password is incorrect", Err: err}
	case errors.Is(err, auth.ErrWeakPassword):
		return &Failure{Kind: KindInvalid, Code: "PASSWORD_POLICY", Message: "new password does not meet the policy", Err: err}
	case errors.Is(err, auth.ErrNoAdmin):
		return &Failure{Kind: KindForbidden, Code: "ADMIN_NOT_INITIALIZED", Message: "admin account is not initialized", Err: err}
	}
	return Classify(err)
}

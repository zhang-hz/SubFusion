package app

import (
	"context"
	"errors"
	"fmt"

	"subfusion/internal/auth"
	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// Kind classifies a use-case failure; internal/server maps it to one HTTP
// status. The kinds are deliberately coarse: the stable API detail is Code.
type Kind int

const (
	KindInternal Kind = iota
	KindBadRequest
	KindInvalid
	KindNotFound
	KindConflict
	KindUnauthorized
	KindForbidden
	KindUnavailable
	KindTimeout
	KindRateLimited
)

// Failure is a classified use-case error. Message is safe to return to the
// client; the wrapped Err keeps context for logs.
type Failure struct {
	Kind        Kind
	Code        string
	Message     string
	Diagnostics domain.Diagnostics
	Err         error
}

// Error implements error.
func (f *Failure) Error() string {
	if f.Err != nil {
		return fmt.Sprintf("%s: %v", f.Message, f.Err)
	}
	return f.Message
}

// Unwrap exposes the underlying error for errors.Is/As.
func (f *Failure) Unwrap() error { return f.Err }

// DiagnosticError carries blocking diagnostics from a generation or import
// phase. Seam implementations return it when the pipeline failed semantically
// (as opposed to infrastructure errors).
type DiagnosticError struct {
	Diagnostics domain.Diagnostics
	Err         error
}

// Error implements error.
func (e *DiagnosticError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return "diagnostics present"
}

// Unwrap exposes the underlying error.
func (e *DiagnosticError) Unwrap() error { return e.Err }

// Diagnostics implements the diagnostic carrier contract.
func (e *DiagnosticError) DiagnosticsList() domain.Diagnostics { return e.Diagnostics }

// diagnosticsFromError extracts blocking diagnostics from an error chain.
func diagnosticsFromError(err error) domain.Diagnostics {
	var carrier interface{ DiagnosticsList() domain.Diagnostics }
	if errors.As(err, &carrier) {
		return carrier.DiagnosticsList()
	}
	return nil
}

// newFailure builds a classified failure.
func newFailure(kind Kind, code, message string, err error) *Failure {
	return &Failure{Kind: kind, Code: code, Message: message, Err: err}
}

// invalid builds a 422-classified failure with optional diagnostics.
func invalid(code, message string, diags ...domain.Diagnostic) *Failure {
	return &Failure{Kind: KindInvalid, Code: code, Message: message, Diagnostics: diags}
}

// badRequest builds a 400-classified failure.
func badRequest(code, message string) *Failure {
	return &Failure{Kind: KindBadRequest, Code: code, Message: message}
}

// notFound builds a 404-classified failure.
func notFound(code, message string) *Failure {
	return &Failure{Kind: KindNotFound, Code: code, Message: message}
}

// conflict builds a 409-classified failure.
func conflict(code, message string, diags ...domain.Diagnostic) *Failure {
	return &Failure{Kind: KindConflict, Code: code, Message: message, Diagnostics: diags}
}

// unavailable builds an explicit "capability not wired" failure.
func unavailable(code, message string) *Failure {
	return &Failure{Kind: KindUnavailable, Code: code, Message: message}
}

// errDiagnostic builds an error diagnostic with a stable code and scope.
func errDiagnostic(code domain.DiagnosticCode, scope domain.Scope, message string) domain.Diagnostic {
	return domain.Diagnostic{Severity: domain.SeverityError, Code: code, Scope: scope, Message: message}
}

// warnDiagnostic builds a warning diagnostic with a stable code and scope.
func warnDiagnostic(code domain.DiagnosticCode, scope domain.Scope, message string) domain.Diagnostic {
	return domain.Diagnostic{Severity: domain.SeverityWarning, Code: code, Scope: scope, Message: message}
}

// Classify maps any error to a Failure. It never returns nil for a non-nil
// error and never exposes unwrapped internal errors to the client.
func Classify(err error) *Failure {
	if err == nil {
		return nil
	}
	var failure *Failure
	if errors.As(err, &failure) {
		return failure
	}
	var diagnosticErr *DiagnosticError
	if errors.As(err, &diagnosticErr) {
		diags := diagnosticErr.Diagnostics
		if len(diags) == 0 {
			diags = domain.Diagnostics{errDiagnostic("VALIDATION", domain.ScopeRender, diagnosticErr.Error())}
		}
		return &Failure{Kind: KindInvalid, Code: "VALIDATION", Message: "input failed validation", Diagnostics: diags, Err: err}
	}
	var rateLimited *auth.RateLimitError
	if errors.As(err, &rateLimited) {
		return &Failure{Kind: KindRateLimited, Code: "RATE_LIMITED", Message: "too many failed login attempts", Err: err}
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &Failure{Kind: KindNotFound, Code: "NOT_FOUND", Message: "resource not found", Err: err}
	case errors.Is(err, store.ErrReferenced):
		return &Failure{Kind: KindConflict, Code: "REFERENCED", Message: "resource is still referenced by a profile", Err: err}
	case errors.Is(err, store.ErrInvalid):
		return &Failure{Kind: KindInvalid, Code: "INVALID", Message: "value violates a documented constraint", Err: err}
	case errors.Is(err, store.ErrContentTooLarge):
		return &Failure{Kind: KindInvalid, Code: "CONTENT_TOO_LARGE", Message: "content exceeds the documented size limit", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &Failure{Kind: KindTimeout, Code: "UPSTREAM_TIMEOUT", Message: "operation timed out", Err: err}
	case errors.Is(err, auth.ErrInvalidCredentials):
		return &Failure{Kind: KindUnauthorized, Code: "AUTH_INVALID", Message: "invalid credentials", Err: err}
	case errors.Is(err, auth.ErrUnauthenticated):
		return &Failure{Kind: KindUnauthorized, Code: "UNAUTHORIZED", Message: "session is not valid", Err: err}
	case errors.Is(err, auth.ErrSessionExpired):
		return &Failure{Kind: KindUnauthorized, Code: "SESSION_EXPIRED", Message: "session expired", Err: err}
	case errors.Is(err, auth.ErrCSRF):
		return &Failure{Kind: KindForbidden, Code: "CSRF_INVALID", Message: "csrf token mismatch", Err: err}
	case errors.Is(err, auth.ErrWeakPassword):
		return &Failure{Kind: KindInvalid, Code: "PASSWORD_POLICY", Message: "new password does not meet the policy", Err: err}
	case errors.Is(err, auth.ErrNoAdmin):
		return &Failure{Kind: KindUnauthorized, Code: "ADMIN_NOT_INITIALIZED", Message: "admin account is not initialized", Err: err}
	}
	return &Failure{Kind: KindInternal, Code: "INTERNAL", Message: "internal error", Err: err}
}

// diagnosticFailure wraps blocking generation/import diagnostics.
func diagnosticFailure(code, message string, diags domain.Diagnostics) *Failure {
	return &Failure{Kind: KindInvalid, Code: code, Message: message, Diagnostics: diags}
}

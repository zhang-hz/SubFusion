package source

import (
	"errors"
	"fmt"
	"strings"

	"subfusion/internal/domain"
	"subfusion/internal/links"
)

// Stable diagnostic codes owned by the source fetch/parse subsystem. Codes are
// part of the API contract; they never change silently.
const (
	// CodeFetch is a network/HTTP failure while pulling a source.
	CodeFetch domain.DiagnosticCode = "SRC_FETCH"
	// CodeURL is an invalid or unsupported source URL.
	CodeURL domain.DiagnosticCode = "SRC_URL"
	// CodeSSRF is a blocked private, loopback, link-local or metadata target.
	CodeSSRF domain.DiagnosticCode = "SRC_SSRF"
	// CodeBody is an oversized or unreadable response body.
	CodeBody domain.DiagnosticCode = "SRC_BODY"
	// CodeGzip is a broken or unsupported content encoding.
	CodeGzip domain.DiagnosticCode = "SRC_GZIP"
	// CodeContentType is a response body type a source can never be.
	CodeContentType domain.DiagnosticCode = "SRC_CONTENT_TYPE"
	// CodeCache reports a fetch-cache read/write failure surfaced as a warning.
	CodeCache domain.DiagnosticCode = "SRC_CACHE"
	// CodeYAML is a strict YAML syntax violation (multi-document, duplicate key,
	// alias cycle or excessive nesting).
	CodeYAML domain.DiagnosticCode = "SRC_YAML"
	// CodeStruct is a structural violation such as a non-mapping document.
	CodeStruct domain.DiagnosticCode = "SRC_STRUCT"
	// CodeNoProxies reports a YAML source without inline proxies.
	CodeNoProxies domain.DiagnosticCode = "SRC_NO_PROXIES"
	// CodeProviderOnly reports a provider-only airport document.
	CodeProviderOnly domain.DiagnosticCode = "SRC_PROVIDER_ONLY"
	// CodeLink is a share-link parse failure.
	CodeLink domain.DiagnosticCode = links.CodeLink
	// CodeEmpty reports empty inline or fetched source content.
	CodeEmpty domain.DiagnosticCode = "SRC_EMPTY"
	// CodeFormat reports an invalid source format selector.
	CodeFormat domain.DiagnosticCode = "SRC_FORMAT"
)

// FetchError describes one failed fetch. Target is always the redacted form of
// the URL: userinfo, query and fragment never appear in messages or
// diagnostics.
type FetchError struct {
	Code    domain.DiagnosticCode
	Target  string
	Status  int
	Message string
	Hint    string
	Err     error
}

// Error implements error.
func (e *FetchError) Error() string {
	if e.Target != "" {
		return fmt.Sprintf("source fetch %s: %s", e.Target, e.Message)
	}
	return "source fetch: " + e.Message
}

// Unwrap exposes the sanitized cause.
func (e *FetchError) Unwrap() error { return e.Err }

// Diagnostic renders the error as a source-scoped diagnostic.
func (e *FetchError) Diagnostic() domain.Diagnostic {
	loc := domain.Location{}
	if e.Target != "" {
		loc["url"] = e.Target
	}
	if e.Status != 0 {
		loc["status"] = e.Status
	}
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     e.Code,
		Scope:    domain.ScopeSource,
		Location: loc,
		Message:  e.Message,
		Hint:     e.Hint,
	}
}

// ParseError carries the complete ordered diagnostics of one failed source
// parse. A failed parse never returns a partial snapshot.
type ParseError struct {
	Diagnostics domain.Diagnostics
	cause       error
}

// Error implements error and lists the first diagnostics for logs.
func (e *ParseError) Error() string {
	if len(e.Diagnostics) == 0 {
		if e.cause != nil {
			return "source parse: " + e.cause.Error()
		}
		return "source parse failed"
	}
	var parts []string
	for i, d := range e.Diagnostics {
		if i >= 3 {
			parts = append(parts, fmt.Sprintf("(+%d more)", len(e.Diagnostics)-i))
			break
		}
		parts = append(parts, fmt.Sprintf("%s: %s", d.Code, d.Message))
	}
	return "source parse: " + strings.Join(parts, "; ")
}

// Unwrap exposes the underlying cause when the failure did not produce
// diagnostics.
func (e *ParseError) Unwrap() error { return e.cause }

// AsDiagnostics extracts the diagnostics carried by an error. Fetch failures
// and unknown errors are rendered as a single SRC_* diagnostic so callers can
// always return a diagnostic list.
func AsDiagnostics(err error) domain.Diagnostics {
	if err == nil {
		return nil
	}
	var pe *ParseError
	if errors.As(err, &pe) {
		return pe.Diagnostics
	}
	var fe *FetchError
	if errors.As(err, &fe) {
		return domain.Diagnostics{fe.Diagnostic()}
	}
	return domain.Diagnostics{{
		Severity: domain.SeverityError,
		Code:     CodeFetch,
		Scope:    domain.ScopeSource,
		Message:  err.Error(),
	}}
}

// errorDiag builds one source-scoped error diagnostic.
func errorDiag(code domain.DiagnosticCode, message, hint string, loc domain.Location) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeSource,
		Location: loc,
		Message:  message,
		Hint:     hint,
	}
}

// warningDiag builds one source-scoped warning diagnostic.
func warningDiag(code domain.DiagnosticCode, message string, loc domain.Location) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityWarning,
		Code:     code,
		Scope:    domain.ScopeSource,
		Location: loc,
		Message:  message,
	}
}

package legacyini

import (
	"errors"
	"strings"

	"subfusion/internal/domain"
)

// Stable diagnostic codes of the INI import contract
// (docs/design/ini-parser.md). The values are part of the public error contract
// and never change silently.
const (
	// CodeMissingRef marks a file, URL or zip member that does not exist.
	CodeMissingRef domain.DiagnosticCode = "INI001"
	// CodeCycle marks an import cycle.
	CodeCycle domain.DiagnosticCode = "INI002"
	// CodeLimit marks a depth/size/item-count limit violation.
	CodeLimit domain.DiagnosticCode = "INI003"
	// CodeEscape marks a path traversal, symlink escape, zip slip or blocked
	// private network target.
	CodeEscape domain.DiagnosticCode = "INI004"
	// CodeGroupType marks an unsupported policy-group type.
	CodeGroupType domain.DiagnosticCode = "INI005"
	// CodeMember marks an unsupported member selector or a PCRE-only construct.
	CodeMember domain.DiagnosticCode = "INI006"
	// CodeSyntax marks a group, ruleset or document syntax error.
	CodeSyntax domain.DiagnosticCode = "INI007"
	// CodeConflict marks a duplicate or conflicting definition.
	CodeConflict domain.DiagnosticCode = "INI008"
	// CodeFetch marks a failed URL fetch.
	CodeFetch domain.DiagnosticCode = "INI009"
	// CodeRegex marks an invalid RE2 regular expression.
	CodeRegex domain.DiagnosticCode = "INI010"
	// CodeMissingEntry marks a request without an entrypoint.
	CodeMissingEntry domain.DiagnosticCode = "INI011"
	// CodeZipPath marks an illegal zip member path.
	CodeZipPath domain.DiagnosticCode = "INI012"
	// CodeUnsupported marks an ignored section/key or a no-op value; it is
	// always a warning.
	CodeUnsupported domain.DiagnosticCode = "INI013"
	// CodeEncoding marks invalid text encoding.
	CodeEncoding domain.DiagnosticCode = "INI014"
	// CodeCompat marks a tolerated historical INI typo that the importer
	// normalized; it is always a warning.
	CodeCompat domain.DiagnosticCode = "INI015"
)

// Error carries blocking import diagnostics while remaining a regular error
// value. DiagnosticsList lets the app layer extract diagnostics from an error
// chain without knowing this type.
type Error struct {
	Diagnostics domain.Diagnostics
}

// Error renders every diagnostic on its own line.
func (e *Error) Error() string {
	if e == nil || len(e.Diagnostics) == 0 {
		return "INI import failed"
	}
	messages := make([]string, 0, len(e.Diagnostics))
	for _, diag := range e.Diagnostics {
		messages = append(messages, string(diag.Code)+": "+diag.Message)
	}
	return strings.Join(messages, "; ")
}

// DiagnosticsList returns the diagnostics carried by the error.
func (e *Error) DiagnosticsList() domain.Diagnostics {
	if e == nil {
		return nil
	}
	return e.Diagnostics
}

// HasErrors reports whether the error carries at least one error-severity
// diagnostic.
func (e *Error) HasErrors() bool {
	if e == nil {
		return false
	}
	return e.Diagnostics.HasErrors()
}

// newError builds an Error from diagnostics.
func newError(diagnostics ...domain.Diagnostic) *Error {
	return &Error{Diagnostics: diagnostics}
}

// diagnosticsOf extracts the diagnostics carried by err, if any.
func diagnosticsOf(err error) domain.Diagnostics {
	var carrier interface {
		DiagnosticsList() domain.Diagnostics
	}
	if errors.As(err, &carrier) {
		return carrier.DiagnosticsList()
	}
	return nil
}

// errorDiag builds an error-severity import diagnostic.
func errorDiag(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeRouting,
		Message:  message,
	}
}

// warningDiag builds a warning-severity import diagnostic.
func warningDiag(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityWarning,
		Code:     code,
		Scope:    domain.ScopeRouting,
		Message:  message,
	}
}

// withLocation attaches a location to a diagnostic.
func withLocation(diag domain.Diagnostic, location domain.Location) domain.Diagnostic {
	if len(location) > 0 {
		diag.Location = location
	}
	return diag
}

// withHint attaches a repair hint to a diagnostic.
func withHint(diag domain.Diagnostic, hint string) domain.Diagnostic {
	diag.Hint = hint
	return diag
}

// originLocation renders an item origin as a diagnostic location. URL origins
// use the documented "url" key, everything else the "file" key.
func originLocation(origin Origin, section string) domain.Location {
	location := domain.Location{}
	if origin.Ref != "" {
		if origin.Kind == sourceURL {
			location["url"] = origin.Ref
		} else {
			location["file"] = origin.Ref
		}
	}
	if origin.Line > 0 {
		location["line"] = origin.Line
	}
	if section != "" {
		location["section"] = section
	}
	return location
}

// Package domain holds SubFusion's pure domain types and value objects.
//
// The package performs no I/O and imports no other internal package: every
// other package depends on it, never the other way around. Values are treated
// as immutable once published: transformation phases return new values instead
// of mutating shared ones.
package domain

import "errors"

// ErrInvalid marks a domain value that violates a documented invariant.
// Validators wrap it with context so callers can classify failures while still
// surfacing the specific violation.
var ErrInvalid = errors.New("invalid domain value")

// Severity classifies a Diagnostic as blocking or informational.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Scope names the subsystem a Diagnostic belongs to.
type Scope string

const (
	ScopeSource  Scope = "source"
	ScopeRouting Scope = "routing"
	ScopeProfile Scope = "profile"
	ScopeRuleset Scope = "ruleset"
	ScopeDNS     Scope = "dns"
	ScopeRender  Scope = "render"
)

// DiagnosticCode is a stable, namespaced error code such as "SRC_YAML" or
// "REF_RULE_TARGET". Prefixes are owned per subsystem; codes are part of the
// public API and configuration contract, so they never change silently.
type DiagnosticCode string

// Location points at the origin of a Diagnostic. Keys are stable:
// "file", "url", "line", "section", "node", "rule_index" and "rule". Values are
// intentionally untyped because the API contract allows either a numeric line
// or a rule text, depending on the diagnostic source.
type Location map[string]any

// Diagnostic is the unified error/warning model shared by import, generation
// and validation. Errors block publication; warnings travel with the current
// configuration metadata and are shown in the UI.
type Diagnostic struct {
	Severity Severity       `json:"severity" yaml:"severity"`
	Code     DiagnosticCode `json:"code" yaml:"code"`
	Scope    Scope          `json:"scope,omitempty" yaml:"scope,omitempty"`
	Location Location       `json:"location,omitempty" yaml:"location,omitempty"`
	Message  string         `json:"message" yaml:"message"`
	Hint     string         `json:"hint,omitempty" yaml:"hint,omitempty"`
}

// Diagnostics is an ordered diagnostic collection.
type Diagnostics []Diagnostic

// HasErrors reports whether any diagnostic blocks publication.
func (ds Diagnostics) HasErrors() bool {
	for _, d := range ds {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

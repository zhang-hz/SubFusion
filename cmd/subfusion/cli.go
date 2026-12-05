package main

import (
	"encoding/json"
	"fmt"
	"io"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// Documented CLI exit codes from docs/design/cli.md.
const (
	exitOK         = 0
	exitFailure    = 1
	exitUsage      = 2
	exitValidation = 3
	exitNotFound   = 4
	exitAuth       = 5
)

// stdinReader is the password source of `admin set-password`. It is a variable
// so tests can inject a reader; production uses os.Stdin.
var stdinReader io.Reader = nil

// exitCodeFor maps a classified use-case failure to a documented exit code.
func exitCodeFor(err error) int {
	failure := app.Classify(err)
	switch failure.Kind {
	case app.KindBadRequest:
		return exitUsage
	case app.KindInvalid:
		return exitValidation
	case app.KindNotFound:
		return exitNotFound
	case app.KindUnauthorized, app.KindForbidden:
		return exitAuth
	case app.KindUnavailable, app.KindTimeout, app.KindRateLimited:
		return exitFailure
	}
	return exitFailure
}

// printFailure writes one classified error to stderr without leaking tokens or
// stack traces.
func printFailure(stderr io.Writer, prefix string, err error) {
	failure := app.Classify(err)
	if failure.Message != "" {
		fmt.Fprintf(stderr, "%s: %s\n", prefix, failure.Message)
	}
	for _, diag := range failure.Diagnostics {
		printDiagnostic(stderr, diag)
	}
}

// printDiagnostic renders one diagnostic in human-readable form.
func printDiagnostic(stderr io.Writer, diag domain.Diagnostic) {
	severity := string(diag.Severity)
	if severity == "" {
		severity = "error"
	}
	fmt.Fprintf(stderr, "%s: [%s] %s\n", severity, diag.Code, diag.Message)
	if diag.Hint != "" {
		fmt.Fprintf(stderr, "  hint: %s\n", diag.Hint)
	}
}

// printDiagnostics renders every diagnostic.
func printDiagnostics(stderr io.Writer, diags domain.Diagnostics) {
	for _, diag := range diags {
		printDiagnostic(stderr, diag)
	}
}

// writeJSON writes one machine-readable CLI result.
func writeJSON(stdout io.Writer, payload any) error {
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(payload)
}

// requireArgs fails with a usage error when required positional arguments are
// missing.
func usageError(stderr io.Writer, command, message string) int {
	fmt.Fprintf(stderr, "subfusion %s: %s\n", command, message)
	return exitUsage
}

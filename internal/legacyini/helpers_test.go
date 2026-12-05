package legacyini

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// repoRoot is the module root relative to the package test directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	return root
}

// fixturePath resolves one fixture path below testdata/fixtures.
func fixturePath(t *testing.T, relative string) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "testdata", "fixtures", filepath.FromSlash(relative))
}

// readFixture reads one testdata/fixtures file.
func readFixture(t *testing.T, relative string) []byte {
	t.Helper()
	content, err := os.ReadFile(fixturePath(t, relative))
	if err != nil {
		t.Fatalf("read fixture %s: %v", relative, err)
	}
	return content
}

// readRepoFile reads one repository file.
func readRepoFile(t *testing.T, relative string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(relative)))
	if err != nil {
		t.Fatalf("read %s: %v", relative, err)
	}
	return content
}

// importPreview runs one import that must succeed.
func importPreview(t *testing.T, req ImportRequest) ImportPreview {
	t.Helper()
	preview, err := Importer{}.Preview(context.Background(), req)
	if err != nil {
		t.Fatalf("Preview: %v\n%s", err, formatDiagnostics(preview.Diagnostics))
	}
	if preview.Diagnostics.HasErrors() {
		t.Fatalf("unexpected error diagnostics:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	return preview
}

// importFailure runs one import that must fail and returns the diagnostics.
func importFailure(t *testing.T, req ImportRequest) ImportPreview {
	t.Helper()
	preview, err := Importer{}.Preview(context.Background(), req)
	if err == nil {
		t.Fatalf("Preview succeeded, want a blocked import; diagnostics:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	if !preview.Diagnostics.HasErrors() {
		t.Fatalf("import failed without error diagnostics: %v", err)
	}
	return preview
}

// requireCode asserts that diagnostics carry the given code at least once.
func requireCode(t *testing.T, diagnostics domain.Diagnostics, code domain.DiagnosticCode) domain.Diagnostic {
	t.Helper()
	for _, diag := range diagnostics {
		if diag.Code == code {
			return diag
		}
	}
	t.Fatalf("diagnostic code %s not found in:\n%s", code, formatDiagnostics(diagnostics))
	return domain.Diagnostic{}
}

// hasCode reports whether diagnostics carry the given code.
func hasCode(diagnostics domain.Diagnostics, code domain.DiagnosticCode) bool {
	for _, diag := range diagnostics {
		if diag.Code == code {
			return true
		}
	}
	return false
}

// formatDiagnostics renders diagnostics for failure messages.
func formatDiagnostics(diagnostics domain.Diagnostics) string {
	var builder strings.Builder
	for _, diag := range diagnostics {
		builder.WriteString("  ")
		builder.WriteString(string(diag.Severity))
		builder.WriteString(" ")
		builder.WriteString(string(diag.Code))
		if len(diag.Location) > 0 {
			builder.WriteString(" ")
			builder.WriteString(fmt.Sprintf("%v", diag.Location))
		}
		builder.WriteString(": ")
		builder.WriteString(diag.Message)
		builder.WriteString("\n")
	}
	return builder.String()
}

// fakeFetcher serves canned remote import references.
type fakeFetcher struct {
	responses map[string][]byte
	errs      map[string]error
	requested []string
	private   []bool
}

// Fetch implements Fetcher.
func (f *fakeFetcher) Fetch(_ context.Context, ref string, allowPrivate bool) ([]byte, error) {
	f.requested = append(f.requested, ref)
	f.private = append(f.private, allowPrivate)
	if err, ok := f.errs[ref]; ok {
		return nil, err
	}
	if content, ok := f.responses[ref]; ok {
		return content, nil
	}
	return nil, errors.New("no canned response for " + ref)
}

// writeImportFile writes one file below root, creating parent directories.
func writeImportFile(t *testing.T, root, relative string, content []byte) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("create directory for %s: %v", relative, err)
	}
	if err := os.WriteFile(full, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", relative, err)
	}
	return full
}

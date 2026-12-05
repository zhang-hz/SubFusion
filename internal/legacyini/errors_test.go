package legacyini

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// TestErrorCodeMatrix covers every documented INI diagnostic code with one
// end-to-end import.
func TestErrorCodeMatrix(t *testing.T) {
	t.Run("INI001 missing reference", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=!!import:missing.txt\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeMissingRef)
	})

	t.Run("INI002 import cycle", func(t *testing.T) {
		dir := t.TempDir()
		writeImportFile(t, dir, "main.ini", []byte("[custom]\nimport=./next.ini\n"))
		writeImportFile(t, dir, "next.ini", []byte("[custom]\nimport=./main.ini\n"))
		preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: dir})
		requireCode(t, preview.Diagnostics, CodeCycle)
	})

	t.Run("INI003 depth limit", func(t *testing.T) {
		dir := t.TempDir()
		writeImportFile(t, dir, "main.ini", []byte("[custom]\nimport=./f1.ini\n"))
		for index := 1; index <= MaxImportDepth+1; index++ {
			content := "[custom]\n"
			if index < MaxImportDepth+1 {
				content += "import=./f" + string(rune('0'+index+1)) + ".ini\n"
			}
			writeImportFile(t, dir, "f"+string(rune('0'+index))+".ini", []byte(content))
		}
		preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: dir})
		requireCode(t, preview.Diagnostics, CodeLimit)
	})

	t.Run("INI004 path escape", func(t *testing.T) {
		dir := t.TempDir()
		writeImportFile(t, dir, "main.ini", []byte("[custom]\nimport=../outside.ini\n"))
		preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: dir})
		requireCode(t, preview.Diagnostics, CodeEscape)
	})

	t.Run("INI005 unsupported group type", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=G`relay`.*\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeGroupType)
	})

	t.Run("INI006 unsupported member syntax", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=G`select`script:test.js\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeMember)
	})

	t.Run("INI007 document syntax", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\nnot-a-key-value-line\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeSyntax)
	})

	t.Run("INI008 conflicting definitions", func(t *testing.T) {
		preview := importPreview(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\n" +
					"custom_proxy_group=A`select`.*\n" +
					"custom_proxy_group=A`url-test`.*`https://cp.example.test/204`300\n" +
					"ruleset=A,[]FINAL\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeConflict)
	})

	t.Run("INI009 URL fetch failure", func(t *testing.T) {
		fetcher := &fakeFetcher{errs: map[string]error{
			"https://cfg.example.test/main.ini": errTestFetch,
		}}
		preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
			Entry: "https://cfg.example.test/main.ini",
		})
		if err == nil {
			t.Fatalf("Preview succeeded, want fetch failure")
		}
		requireCode(t, preview.Diagnostics, CodeFetch)
	})

	t.Run("INI010 invalid regex", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=G`select`([a-z)\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeRegex)
	})

	t.Run("INI011 missing entrypoint", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{})
		requireCode(t, preview.Diagnostics, CodeMissingEntry)
	})

	t.Run("INI012 illegal zip path", func(t *testing.T) {
		var buffer bytes.Buffer
		writer := zip.NewWriter(&buffer)
		entry, err := writer.Create("../evil.ini")
		if err != nil {
			t.Fatalf("create zip member: %v", err)
		}
		if _, err := entry.Write([]byte("[custom]\n")); err != nil {
			t.Fatalf("write zip member: %v", err)
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("close zip: %v", err)
		}
		preview := importFailure(t, ImportRequest{Entry: "main.ini", Zip: buffer.Bytes()})
		requireCode(t, preview.Diagnostics, CodeZipPath)
	})

	t.Run("INI013 unsupported section", func(t *testing.T) {
		preview := importPreview(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=A`select`.*\nruleset=A,[]FINAL\n[mystery]\nkey=value\n"),
			},
		})
		diag := requireCode(t, preview.Diagnostics, CodeUnsupported)
		if diag.Severity != domain.SeverityWarning {
			t.Fatalf("INI013 severity = %s", diag.Severity)
		}
	})

	t.Run("INI014 encoding error", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": {0x5b, 0x63, 0xff, 0x5d, 0x0a},
			},
		})
		requireCode(t, preview.Diagnostics, CodeEncoding)
	})

	t.Run("INI015 historical typo normalized", func(t *testing.T) {
		preview := importPreview(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\n" +
					"custom_proxy_group=A`select`.[]DIRECT\n" +
					"ruleset=A,[]FINAL\n"),
			},
		})
		diag := requireCode(t, preview.Diagnostics, CodeCompat)
		if diag.Severity != domain.SeverityWarning {
			t.Fatalf("INI015 severity = %s", diag.Severity)
		}
	})
}

// TestDiagnosticLocations verifies that import diagnostics carry file, line and
// section information for the UI.
func TestDiagnosticLocations(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n\ncustom_proxy_group=G`relay`.*\n"),
		},
	})
	diag := requireCode(t, preview.Diagnostics, CodeGroupType)
	if diag.Location["file"] != "main.ini" {
		t.Fatalf("file location = %v", diag.Location)
	}
	if line, ok := diag.Location["line"].(int); !ok || line != 3 {
		t.Fatalf("line location = %v", diag.Location["line"])
	}
	if diag.Location["section"] != "custom" {
		t.Fatalf("section location = %v", diag.Location["section"])
	}
	if diag.Scope != domain.ScopeRouting {
		t.Fatalf("scope = %q", diag.Scope)
	}
	if diag.Hint == "" {
		t.Fatalf("INI005 should carry a repair hint")
	}
}

// TestErrorCarrier verifies the documented error extraction seam.
func TestErrorCarrier(t *testing.T) {
	importErr := &Error{Diagnostics: domain.Diagnostics{warningDiag(CodeUnsupported, "ignored key")}}
	var carrier interface{ DiagnosticsList() domain.Diagnostics }
	if !errors.As(error(importErr), &carrier) {
		t.Fatalf("Error does not satisfy the diagnostics carrier interface")
	}
	if len(diagnosticsOf(importErr)) != 1 {
		t.Fatalf("diagnosticsOf = %+v", diagnosticsOf(importErr))
	}
	if !strings.Contains(importErr.Error(), "INI013") {
		t.Fatalf("Error() = %q", importErr.Error())
	}

	preview := importFailure(t, ImportRequest{Entry: "missing.ini", ImportRoot: t.TempDir()})
	if !hasCode(preview.Diagnostics, CodeMissingRef) {
		t.Fatalf("missing diagnostics:\n%s", formatDiagnostics(preview.Diagnostics))
	}
}

// errTestFetch is one canned fetcher failure.
var errTestFetch = errFetchFailure("canned failure")

// errFetchFailure is a minimal error implementation for fetcher tests.
type errFetchFailure string

// Error implements error.
func (e errFetchFailure) Error() string { return string(e) }

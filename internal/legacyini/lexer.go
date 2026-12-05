package legacyini

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"subfusion/internal/domain"
)

// utf8BOM is the optional byte order mark accepted at the start of a file.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

const importDirectivePrefix = "!!import:"

// documentEntry is one significant line of a document-mode INI file. A line is
// either a key/value pair (Section/Key/Value) or a bare !!import: directive
// (Import=true, Value=reference).
type documentEntry struct {
	Section string
	Key     string
	Value   string
	Line    int
	Import  bool
}

// fragmentEntry is one significant line of a fragment-mode file. Fragment lines
// carry no section or key; they are plain item values or nested !!import:
// directives.
type fragmentEntry struct {
	Value  string
	Line   int
	Import bool
}

// lexDocument tokenizes one complete INI document. UTF-8 is validated, an
// optional BOM is stripped, CRLF and LF are accepted and a missing trailing
// newline is fine. Lines whose first non-blank character is ';', '#' or "//"
// are comments; inline comments are never stripped. Section names are folded to
// lower case. Duplicate keys are preserved in order.
func lexDocument(content []byte, origin Origin) ([]documentEntry, domain.Diagnostics) {
	lines, diagnostics := splitINILines(content, origin)
	if diagnostics.HasErrors() {
		return nil, diagnostics
	}
	var (
		entries     []documentEntry
		section     string
		sectionSeen bool
	)
	for index, raw := range lines {
		line := index + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || isINILineComment(trimmed) {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			if !strings.HasSuffix(trimmed, "]") {
				diagnostics = append(diagnostics, documentSyntaxDiag(origin, line, section,
					"malformed section header "+trimmed))
				continue
			}
			name := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if name == "" || strings.ContainsAny(name, "[]") {
				diagnostics = append(diagnostics, documentSyntaxDiag(origin, line, section,
					"invalid section name in "+trimmed))
				continue
			}
			section = strings.ToLower(name)
			sectionSeen = true
			continue
		}
		if reference, ok := importDirective(trimmed); ok {
			entries = append(entries, documentEntry{Line: line, Value: reference, Import: true})
			continue
		}
		separator := strings.IndexByte(trimmed, '=')
		if separator < 0 {
			diagnostics = append(diagnostics, withHint(
				documentSyntaxDiag(origin, line, section,
					"document mode expects [section], key=value or a !!import: line"),
				"fragment files may only be referenced with an item-level !!import:"))
			continue
		}
		if !sectionSeen {
			diagnostics = append(diagnostics, withHint(
				documentSyntaxDiag(origin, line, section, "key outside any [section]"),
				"document-mode keys must follow a section header; bare item lines are fragment content"))
			continue
		}
		entries = append(entries, documentEntry{
			Section: section,
			Key:     strings.ToLower(strings.TrimSpace(trimmed[:separator])),
			Value:   strings.TrimSpace(trimmed[separator+1:]),
			Line:    line,
		})
	}
	return entries, diagnostics
}

// lexFragment tokenizes one item-level fragment. Every non-blank, non-comment
// line is one item; a line starting with !!import: is a nested fragment
// reference. Fragment mode has no section/key syntax errors.
func lexFragment(content []byte, origin Origin) ([]fragmentEntry, domain.Diagnostics) {
	lines, diagnostics := splitINILines(content, origin)
	if diagnostics.HasErrors() {
		return nil, diagnostics
	}
	entries := make([]fragmentEntry, 0, len(lines))
	for index, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || isINILineComment(trimmed) {
			continue
		}
		if reference, ok := importDirective(trimmed); ok {
			entries = append(entries, fragmentEntry{Value: reference, Line: index + 1, Import: true})
			continue
		}
		entries = append(entries, fragmentEntry{Value: trimmed, Line: index + 1})
	}
	return entries, diagnostics
}

// splitINILines validates encoding and splits content into lines without the
// terminator. A BOM is stripped once at the start; CRLF is normalized by
// dropping the trailing carriage return.
func splitINILines(content []byte, origin Origin) ([]string, domain.Diagnostics) {
	if !utf8.Valid(content) {
		return nil, domain.Diagnostics{withLocation(errorDiag(CodeEncoding,
			"imported text is not valid UTF-8"), originLocation(origin, ""))}
	}
	content = bytes.TrimPrefix(content, utf8BOM)
	if len(content) == 0 {
		return nil, nil
	}
	lines := strings.Split(string(content), "\n")
	for index := range lines {
		lines[index] = strings.TrimSuffix(lines[index], "\r")
	}
	return lines, nil
}

// isINILineComment reports whether a trimmed line is a whole-line comment.
func isINILineComment(trimmed string) bool {
	return strings.HasPrefix(trimmed, ";") ||
		strings.HasPrefix(trimmed, "#") ||
		strings.HasPrefix(trimmed, "//")
}

// importDirective parses a "!!import:reference" line or value.
func importDirective(trimmed string) (string, bool) {
	if !strings.HasPrefix(trimmed, importDirectivePrefix) {
		return "", false
	}
	return strings.TrimSpace(trimmed[len(importDirectivePrefix):]), true
}

// documentSyntaxDiag builds one document-syntax diagnostic at a line.
func documentSyntaxDiag(origin Origin, line int, section, message string) domain.Diagnostic {
	location := originLocation(origin, section)
	location["line"] = line
	return withLocation(errorDiag(CodeSyntax, message), location)
}

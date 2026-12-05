package legacyini

import (
	"strings"
	"testing"
)

func TestLexDocumentEncodingAndLayout(t *testing.T) {
	content := []byte("\xef\xbb\xbf; leading comment\r\n" +
		"[Custom]\r\n" +
		"# another comment\r\n" +
		"// and another\r\n" +
		"custom_proxy_group=🚀 节点选择`select`.*\r\n" +
		"rename=old@new\r\n" +
		"rename=second@third\r\n" +
		"\t\r\n" +
		"ruleset=Direct,https://rules.example.test/list.txt#fragment")
	entries, diagnostics := lexDocument(content, Origin{Ref: "main.ini", Kind: sourceFile})
	if diagnostics.HasErrors() {
		t.Fatalf("lexDocument diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4: %+v", len(entries), entries)
	}
	if entries[0].Section != "custom" {
		t.Fatalf("section = %q, want folded custom", entries[0].Section)
	}
	if entries[0].Key != "custom_proxy_group" || entries[0].Value != "🚀 节点选择`select`.*" {
		t.Fatalf("first entry = %+v", entries[0])
	}
	// Duplicate keys keep file order and line numbers.
	if entries[1].Key != "rename" || entries[1].Line != 6 || entries[2].Value != "second@third" || entries[2].Line != 7 {
		t.Fatalf("duplicate keys not preserved in order: %+v %+v", entries[1], entries[2])
	}
	// Inline "#" is not an inline comment.
	if entries[3].Value != "Direct,https://rules.example.test/list.txt#fragment" {
		t.Fatalf("inline comment stripped: %q", entries[3].Value)
	}
}

func TestLexDocumentLineComments(t *testing.T) {
	content := "  ; indented semicolon\n  # indented hash\n  // indented slashes\n[custom]\n"
	entries, diagnostics := lexDocument([]byte(content), Origin{Ref: "main.ini", Kind: sourceFile})
	if diagnostics.HasErrors() {
		t.Fatalf("lexDocument diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %d, want 0", len(entries))
	}
}

func TestLexDocumentEmptyValues(t *testing.T) {
	content := "[custom]\nkey=\n=value\nspaced  =  value with spaces  \n"
	entries, diagnostics := lexDocument([]byte(content), Origin{Ref: "main.ini", Kind: sourceFile})
	if diagnostics.HasErrors() {
		t.Fatalf("lexDocument diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	if entries[0].Key != "key" || entries[0].Value != "" {
		t.Fatalf("empty value = %+v", entries[0])
	}
	if entries[1].Key != "" || entries[1].Value != "value" {
		t.Fatalf("empty key = %+v", entries[1])
	}
	if entries[2].Key != "spaced" || entries[2].Value != "value with spaces" {
		t.Fatalf("trim = %+v", entries[2])
	}
}

func TestLexDocumentBareImportDirective(t *testing.T) {
	content := "[custom]\n!!import:./extra.ini\ncustom_proxy_group=g`select`[]DIRECT\n"
	entries, diagnostics := lexDocument([]byte(content), Origin{Ref: "main.ini", Kind: sourceFile})
	if diagnostics.HasErrors() {
		t.Fatalf("lexDocument diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(entries) != 2 || !entries[0].Import || entries[0].Value != "./extra.ini" || entries[0].Line != 2 {
		t.Fatalf("bare import entry = %+v", entries)
	}
}

func TestLexDocumentSyntaxErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		line    int
	}{
		{"bare line", "[custom]\nthis is not a key\n", 2},
		{"key before section", "custom_proxy_group=g`select`[]DIRECT\n[custom]\n", 1},
		{"unclosed section", "[custom\nkey=value\n", 1},
		{"empty section", "[]\nkey=value\n", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, diagnostics := lexDocument([]byte(tt.content), Origin{Ref: "main.ini", Kind: sourceFile})
			diag := requireCode(t, diagnostics, CodeSyntax)
			if line, ok := diag.Location["line"].(int); !ok || line != tt.line {
				t.Fatalf("diagnostic line = %v, want %d", diag.Location["line"], tt.line)
			}
		})
	}
}

func TestLexDocumentEncodingError(t *testing.T) {
	_, diagnostics := lexDocument([]byte{'[', 'c', 0xff, ']'}, Origin{Ref: "main.ini", Kind: sourceFile})
	requireCode(t, diagnostics, CodeEncoding)
}

func TestLexFragment(t *testing.T) {
	content := []byte("\xef\xbb\xbf; comment\r\n" +
		"🚀 大流量`select`.*\r\n" +
		"\r\n" +
		"!!import:more.txt\r\n" +
		"🇭🇰 香港`url-test`(港|HK)`https://cp.example.test/204`300,,50")
	entries, diagnostics := lexFragment(content, Origin{Ref: "groups.txt", Kind: sourceFile})
	if diagnostics.HasErrors() {
		t.Fatalf("lexFragment diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3: %+v", len(entries), entries)
	}
	if entries[0].Value != "🚀 大流量`select`.*" || entries[0].Line != 2 {
		t.Fatalf("first fragment entry = %+v", entries[0])
	}
	if !entries[1].Import || entries[1].Value != "more.txt" {
		t.Fatalf("nested import entry = %+v", entries[1])
	}
	if entries[2].Line != 5 {
		t.Fatalf("line = %d, want 5", entries[2].Line)
	}
}

func TestLexFragmentEncodingError(t *testing.T) {
	_, diagnostics := lexFragment([]byte{0xfe, 0xff}, Origin{Ref: "groups.txt", Kind: sourceFile})
	requireCode(t, diagnostics, CodeEncoding)
}

func TestLexDocumentMissingTrailingNewline(t *testing.T) {
	entries, diagnostics := lexDocument([]byte("[custom]\nkey=value"), Origin{Ref: "main.ini", Kind: sourceFile})
	if diagnostics.HasErrors() {
		t.Fatalf("diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(entries) != 1 || entries[0].Value != "value" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestImportDirective(t *testing.T) {
	if reference, ok := importDirective("!!import: ./a.txt "); !ok || reference != "./a.txt" {
		t.Fatalf("directive = %q ok=%v", reference, ok)
	}
	if _, ok := importDirective("key=value"); ok {
		t.Fatalf("non-directive accepted")
	}
	if reference, ok := importDirective(strings.Repeat("x", 10)); ok || reference != "" {
		t.Fatalf("prefix match accepted")
	}
}

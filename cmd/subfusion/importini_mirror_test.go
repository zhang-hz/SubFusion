package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeImportINIFixture writes one minimal importable INI document.
func writeImportINIFixture(t *testing.T) (root, entry string) {
	t.Helper()
	root = t.TempDir()
	entry = filepath.Join(root, "main.ini")
	content := "[custom]\ncustom_proxy_group=Proxy`select`.*\nruleset=Proxy,[]FINAL\n"
	if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	return root, entry
}

// TestImportINIGitHubMirrorFlag pins the CLI flag contract: an invalid prefix is
// a usage error, and a valid prefix is accepted and normalized for the importer.
func TestImportINIGitHubMirrorFlag(t *testing.T) {
	root, entry := writeImportINIFixture(t)
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"import-ini", "--entry", entry, "--import-root", root,
		"--github-mirror", "https://mirror.example/?token=1",
	}, &stdout, &stderr, nil)
	if code != exitUsage {
		t.Fatalf("invalid --github-mirror exit = %d, want %d (stderr=%s)", code, exitUsage, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--github-mirror") {
		t.Fatalf("usage error does not name the flag: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"import-ini", "--entry", entry, "--import-root", root,
		"--github-mirror", "https://mirror.example",
	}, &stdout, &stderr, nil)
	if code != exitOK {
		t.Fatalf("valid --github-mirror exit = %d, want %d (stderr=%s)", code, exitOK, stderr.String())
	}
	model := stdout.String()
	if !strings.Contains(model, "MATCH,Proxy") || !strings.Contains(model, "version: 1") {
		t.Fatalf("stdout does not carry the converted routing model: %s", model)
	}
}

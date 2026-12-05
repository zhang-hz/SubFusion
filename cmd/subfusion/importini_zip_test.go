package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"subfusion/internal/routing"
)

// writeZipBundle writes the given members into a zip archive inside dir.
func writeZipBundle(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, "bundle.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	writer := zip.NewWriter(file)
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip member %s: %v", name, err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatalf("write zip member %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
	return path
}

// zipEntryINI is the entry document packed at the zip root; it imports one
// further INI document that exists only inside the bundle.
const zipEntryINI = "[custom]\n" +
	"import=./ini/extra.ini\n" +
	"custom_proxy_group=Proxy`select`.*\n" +
	"enable_rule_generator=false\n"

// zipExtraINI is the zip-internal whole-file import target.
const zipExtraINI = "[custom]\n" +
	"custom_proxy_group=HK`url-test`(港|HK)`https://cp.example.test/generate_204`300,,50\n"

// readRoutingYAML reads and validates one written routing model.
func readRoutingYAML(t *testing.T, path string) string {
	t.Helper()
	model, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read routing output: %v", err)
	}
	if _, err := routing.Parse(model); err != nil {
		t.Fatalf("routing output does not parse: %v\n%s", err, model)
	}
	return string(model)
}

// TestImportINIZipOnlyEntry verifies that an entry which exists only inside
// --zip is accepted and that its zip-internal references resolve there too.
func TestImportINIZipOnlyEntry(t *testing.T) {
	dir := t.TempDir()
	zipPath := writeZipBundle(t, dir, map[string]string{
		"main.ini":      zipEntryINI,
		"ini/extra.ini": zipExtraINI,
	})
	outputPath := filepath.Join(dir, "routing.yaml")
	code, stdout, stderr := runCLI(t, "import-ini",
		"--entry", "main.ini",
		"--zip", zipPath,
		"--import-root", dir,
		"-o", outputPath,
	)
	if code != 0 {
		t.Fatalf("zip-only import-ini = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "wrote") {
		t.Fatalf("stdout = %q", stdout)
	}
	model := readRoutingYAML(t, outputPath)
	for _, fragment := range []string{"Proxy", "HK"} {
		if !strings.Contains(model, fragment) {
			t.Fatalf("routing output misses %q:\n%s", fragment, model)
		}
	}
}

// TestImportINIZipEntryWithLocalLayers verifies that a zip-only entry combines
// with local --layer files inside the import root.
func TestImportINIZipEntryWithLocalLayers(t *testing.T) {
	dir := t.TempDir()
	zipPath := writeZipBundle(t, dir, map[string]string{
		"main.ini":      zipEntryINI,
		"ini/extra.ini": zipExtraINI,
	})
	layerPath := filepath.Join(dir, "layers", "override.ini")
	if err := os.MkdirAll(filepath.Dir(layerPath), 0o700); err != nil {
		t.Fatalf("create layer dir: %v", err)
	}
	if err := os.WriteFile(layerPath, []byte("[custom]\ncustom_proxy_group=JP`select`(JP|Japan)\n"), 0o600); err != nil {
		t.Fatalf("write layer: %v", err)
	}
	outputPath := filepath.Join(dir, "routing.yaml")
	code, stdout, stderr := runCLI(t, "import-ini",
		"--entry", "main.ini",
		"--zip", zipPath,
		"--layer", layerPath,
		"--import-root", dir,
		"-o", outputPath,
	)
	if code != 0 {
		t.Fatalf("zip+layer import-ini = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	model := readRoutingYAML(t, outputPath)
	for _, fragment := range []string{"Proxy", "HK", "JP"} {
		if !strings.Contains(model, fragment) {
			t.Fatalf("routing output misses %q:\n%s", fragment, model)
		}
	}
}

// TestImportINIZipMissingEntry confirms a missing zip entry still fails with a
// diagnostic instead of producing output.
func TestImportINIZipMissingEntry(t *testing.T) {
	dir := t.TempDir()
	zipPath := writeZipBundle(t, dir, map[string]string{
		"other.ini": "[custom]\n",
	})
	outputPath := filepath.Join(dir, "routing.yaml")
	code, stdout, stderr := runCLI(t, "import-ini",
		"--entry", "main.ini",
		"--zip", zipPath,
		"--import-root", dir,
		"-o", outputPath,
	)
	if code == 0 {
		t.Fatalf("missing zip entry succeeded: stdout=%q", stdout)
	}
	if stderr == "" {
		t.Fatalf("missing zip entry produced no diagnostic")
	}
	if _, err := os.Stat(outputPath); !os.IsNotExist(err) {
		t.Fatalf("missing zip entry produced partial output: %v", err)
	}
}

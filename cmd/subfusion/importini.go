package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"subfusion/internal/app"
	"subfusion/internal/githubmirror"
)

// stringList collects a repeatable string flag.
type stringList []string

// String implements flag.Value.
func (l *stringList) String() string { return strings.Join(*l, ",") }

// Set implements flag.Value.
func (l *stringList) Set(value string) error {
	*l = append(*l, value)
	return nil
}

// runImportINI implements `subfusion import-ini`: it reads the INI entry, quoted
// layers, referenced files, zip payload and URLs, converts them to the native
// routing model and writes the routing YAML. It never writes the service
// database and produces no partial output on failure.
func runImportINI(args []string, stdout, stderr io.Writer, _ []string) int {
	fs := flag.NewFlagSet("import-ini", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		entry        string
		importRoot   string
		zipPath      string
		outputPath   string
		githubMirror string
		jsonOutput   bool
		layers       stringList
		files        stringList
		urls         stringList
	)
	fs.StringVar(&entry, "entry", "", "entry INI file")
	fs.StringVar(&importRoot, "import-root", "", "root directory limiting local references")
	fs.StringVar(&zipPath, "zip", "", "zip bundle")
	fs.StringVar(&outputPath, "o", "", "output routing YAML file")
	fs.StringVar(&githubMirror, "github-mirror", "", "GitHub file mirror prefix applied to GitHub download URLs")
	fs.BoolVar(&jsonOutput, "json", false, "machine-readable output")
	fs.Var(&layers, "layer", "layer INI file (repeatable)")
	fs.Var(&files, "file", "path=localpath reference mapping (repeatable)")
	fs.Var(&urls, "url", "remote import URL (repeatable)")
	if err := fs.Parse(args); err != nil {
		return usageError(stderr, "import-ini", err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "import-ini", "unexpected argument "+fs.Arg(0))
	}
	if entry == "" {
		return usageError(stderr, "import-ini", "--entry is required")
	}
	mirrorPrefix, mirrorErr := githubmirror.Parse(githubMirror)
	if mirrorErr != nil {
		return usageError(stderr, "import-ini", "--github-mirror: "+mirrorErr.Error())
	}
	root := importRoot
	if root == "" {
		root = "."
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return usageError(stderr, "import-ini", "invalid --import-root: "+err.Error())
	}
	request := app.ImportRequest{
		Entry:               entry,
		ImportRoot:          rootAbs,
		URLs:                append([]string{}, urls...),
		Files:               map[string][]byte{},
		GitHubMirrorPrefix:  mirrorPrefix.String(),
		GitHubMirrorTargets: githubmirror.DefaultTargets(),
	}
	// The entry may live only inside --zip: pre-reading it from the import root
	// is an optimization, not a requirement. A missing local entry is left for
	// the resolver, which looks it up in the zip bundle before the local root.
	entryContent, entryErr := readLocalWithin(rootAbs, entry)
	switch {
	case entryErr == nil:
		request.Files[filepath.ToSlash(entry)] = entryContent
	case zipPath == "":
		fmt.Fprintf(stderr, "subfusion import-ini: read entry: %v\n", entryErr)
		return exitNotFound
	}
	for _, layer := range layers {
		content, err := readLocalWithin(rootAbs, layer)
		if err != nil {
			fmt.Fprintf(stderr, "subfusion import-ini: read layer: %v\n", err)
			return exitNotFound
		}
		request.Layers = append(request.Layers, app.ImportLayer{Name: filepath.Base(layer), Content: content})
	}
	for _, mapping := range files {
		reference, local, ok := strings.Cut(mapping, "=")
		if !ok || strings.TrimSpace(reference) == "" || strings.TrimSpace(local) == "" {
			return usageError(stderr, "import-ini", "--file must be path=localpath")
		}
		content, err := readLocalWithin(rootAbs, local)
		if err != nil {
			fmt.Fprintf(stderr, "subfusion import-ini: read referenced file: %v\n", err)
			return exitNotFound
		}
		request.Files[filepath.ToSlash(reference)] = content
	}
	if zipPath != "" {
		if !withinRoot(rootAbs, zipPath) {
			return usageError(stderr, "import-ini", "--zip must stay inside --import-root")
		}
		content, err := os.ReadFile(zipPath)
		if err != nil {
			fmt.Fprintf(stderr, "subfusion import-ini: read zip: %v\n", err)
			return exitNotFound
		}
		request.Zip = content
	}

	preview, err := app.ImportINI(context.Background(), app.NewLegacyINIImporter(), request)
	if err != nil {
		printFailure(stderr, "subfusion import-ini", err)
		return exitCodeFor(err)
	}
	if preview.Diagnostics.HasErrors() {
		printDiagnostics(stderr, preview.Diagnostics)
		if jsonOutput {
			_ = writeJSON(stdout, map[string]any{"ok": false, "diagnostics": preview.Diagnostics})
		}
		return exitValidation
	}
	model := ""
	counts := app.RoutingCounts{}
	if preview.Routing != nil {
		model = preview.Routing.Model
		counts = preview.Routing.Counts
	}
	if outputPath != "" {
		if err := os.WriteFile(outputPath, []byte(model), 0o600); err != nil {
			fmt.Fprintf(stderr, "subfusion import-ini: write %s: %v\n", outputPath, err)
			return exitFailure
		}
	}
	if jsonOutput {
		payload := map[string]any{
			"ok":          true,
			"routing":     map[string]any{"model": model, "counts": counts},
			"report":      preview.Report,
			"tree":        preview.Tree,
			"diagnostics": preview.Diagnostics,
		}
		if outputPath != "" {
			payload["output"] = outputPath
		}
		if err := writeJSON(stdout, payload); err != nil {
			fmt.Fprintf(stderr, "subfusion import-ini: encode result: %v\n", err)
			return exitFailure
		}
		return exitOK
	}
	printDiagnostics(stderr, preview.Diagnostics)
	if outputPath != "" {
		fmt.Fprintf(stdout, "wrote %s\n", outputPath)
		return exitOK
	}
	_, _ = io.WriteString(stdout, model)
	return exitOK
}

// readLocalWithin reads a local file and rejects paths escaping the import root.
func readLocalWithin(rootAbs, name string) ([]byte, error) {
	if !withinRoot(rootAbs, name) {
		return nil, errors.New("path escapes the import root")
	}
	return os.ReadFile(name)
}

// withinRoot reports whether path stays inside root after resolution.
func withinRoot(rootAbs, name string) bool {
	abs, err := filepath.Abs(name)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(rootAbs, abs)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

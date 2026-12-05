package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// runValidate implements `subfusion validate`: it runs the internal semantic
// checks plus `mihomo -t` on an existing mihomo YAML file. A missing validator
// seam is an explicit failure, never a silent pass.
func runValidate(args []string, stdout, stderr io.Writer, _ []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		configPath string
		mihomoPath string
		geodataDir string
		jsonOutput bool
	)
	fs.StringVar(&configPath, "f", "", "configuration file to validate")
	fs.StringVar(&mihomoPath, "mihomo", "", "mihomo binary path")
	fs.StringVar(&geodataDir, "geodata", "", "geodata directory")
	fs.BoolVar(&jsonOutput, "json", false, "machine-readable output")
	if err := fs.Parse(args); err != nil {
		return usageError(stderr, "validate", err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "validate", "unexpected argument "+fs.Arg(0))
	}
	if configPath == "" {
		return usageError(stderr, "validate", "-f is required")
	}
	// The paths are forwarded to the real validator adapter during integration.
	_ = mihomoPath
	_ = geodataDir

	data, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion validate: read %s: %v\n", configPath, err)
		return exitNotFound
	}
	builder := app.NewBuilder(app.BuildDeps{})
	result, err := builder.Validate(context.Background(), app.Candidate{
		Config:     data,
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		printFailure(stderr, "subfusion validate", err)
		return exitCodeFor(err)
	}
	if !result.OK {
		printDiagnostics(stderr, result.Diags)
		if jsonOutput {
			_ = writeJSON(stdout, map[string]any{"ok": false, "diagnostics": result.Diags})
		}
		return exitValidation
	}
	if jsonOutput {
		if err := writeJSON(stdout, map[string]any{"ok": true, "diagnostics": result.Diags}); err != nil {
			fmt.Fprintf(stderr, "subfusion validate: encode result: %v\n", err)
			return exitFailure
		}
		return exitOK
	}
	printDiagnostics(stderr, result.Diags)
	fmt.Fprintf(stdout, "%s is valid\n", configPath)
	return exitOK
}

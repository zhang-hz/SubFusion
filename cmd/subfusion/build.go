package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"subfusion/internal/app"
	"subfusion/internal/domain"
)

// runBuild implements `subfusion build`: it reads one strict bundle, runs the
// same generation core as the HTTP refresh path and writes the resulting mihomo
// configuration. It never reads or writes the service database.
func runBuild(args []string, stdout, stderr io.Writer, _ []string) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		bundlePath    string
		outputPath    string
		mihomoPath    string
		geodataDir    string
		publicBaseURL string
		validate      bool
		jsonOutput    bool
	)
	fs.StringVar(&bundlePath, "p", "", "bundle input file")
	fs.StringVar(&outputPath, "o", "", "output configuration file")
	fs.StringVar(&mihomoPath, "mihomo", "", "mihomo binary used by --validate")
	fs.StringVar(&geodataDir, "geodata", "", "geodata directory used by --validate")
	fs.StringVar(&publicBaseURL, "public-base-url", "", "public base URL for provider mode")
	fs.BoolVar(&validate, "validate", false, "run internal and mihomo validation")
	fs.BoolVar(&jsonOutput, "json", false, "machine-readable output")
	if err := fs.Parse(args); err != nil {
		return usageError(stderr, "build", err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "build", "unexpected argument "+fs.Arg(0))
	}
	if bundlePath == "" || outputPath == "" {
		return usageError(stderr, "build", "-p and -o are required")
	}
	if mihomoPath == "" {
		mihomoPath = domain.DefaultSettings().MihomoBinary
	}

	data, err := os.ReadFile(bundlePath)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion build: read bundle: %v\n", err)
		return exitNotFound
	}
	bundle, err := parseBundle(data)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion build: %v\n", err)
		return exitValidation
	}
	request, err := buildRequestFromBundle(bundle, filepath.Dir(bundlePath), publicBaseURL, validate)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion build: %v\n", err)
		return exitValidation
	}
	builder := app.NewBuilder(app.BuildDeps{
		Fetcher:       app.NewSourceFetcher(),
		Parser:        app.NewSourceParser(),
		Generator:     app.NewFusionGenerator(),
		Validator:     app.NewValidator(mihomoPath, geodataDir, "", 0),
		RoutingParser: app.NewRoutingParser(),
	})
	result, err := builder.Build(context.Background(), request)
	if err != nil {
		printFailure(stderr, "subfusion build", err)
		if errors.Is(err, context.DeadlineExceeded) {
			return exitFailure
		}
		return exitCodeFor(err)
	}
	printDiagnostics(stderr, result.Diagnostics)
	if err := os.WriteFile(outputPath, result.Config, 0o600); err != nil {
		fmt.Fprintf(stderr, "subfusion build: write %s: %v\n", outputPath, err)
		return exitFailure
	}
	if jsonOutput {
		payload := map[string]any{
			"ok":          true,
			"output":      outputPath,
			"diagnostics": result.Diagnostics,
		}
		if err := writeJSON(stdout, payload); err != nil {
			fmt.Fprintf(stderr, "subfusion build: encode result: %v\n", err)
			return exitFailure
		}
		return exitOK
	}
	fmt.Fprintf(stdout, "wrote %s (%d bytes)\n", outputPath, len(result.Config))
	return exitOK
}

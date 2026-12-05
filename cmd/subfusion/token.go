package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"subfusion/internal/auth"
	"subfusion/internal/domain"
)

// runSubscriptionToken implements `subfusion subscription-token rotate`: it
// replaces the instance-wide token so every old subscription/provider URL stops
// working immediately. The new token is printed to stdout only.
func runSubscriptionToken(args []string, stdout, stderr io.Writer, env []string) int {
	if len(args) == 0 || args[0] != "rotate" {
		fmt.Fprintln(stderr, "subfusion subscription-token: expected subcommand rotate")
		return exitUsage
	}
	fs := flag.NewFlagSet("subscription-token rotate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		dataDir    string
		jsonOutput bool
	)
	fs.StringVar(&dataDir, "data-dir", "", "data directory")
	fs.BoolVar(&jsonOutput, "json", false, "machine-readable output")
	if err := fs.Parse(args[1:]); err != nil {
		return usageError(stderr, "subscription-token rotate", err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "subscription-token rotate", "unexpected argument "+fs.Arg(0))
	}
	database, err := openExistingDatabase(dataDirFromArgs(dataDir, env))
	if err != nil {
		if errors.Is(err, errDatabaseMissing) {
			fmt.Fprintf(stderr, "subfusion subscription-token rotate: %v\n", err)
			return exitNotFound
		}
		fmt.Fprintf(stderr, "subfusion subscription-token rotate: open database: %v\n", err)
		return exitFailure
	}
	defer database.Close()

	ctx := context.Background()
	settings, err := database.GetSettings(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion subscription-token rotate: read settings: %v\n", err)
		return exitFailure
	}
	token, err := auth.NewToken()
	if err != nil {
		fmt.Fprintf(stderr, "subfusion subscription-token rotate: generate token: %v\n", err)
		return exitFailure
	}
	settings.SubscriptionToken = domain.SubscriptionToken(token)
	if err := database.PutSettings(ctx, settings); err != nil {
		fmt.Fprintf(stderr, "subfusion subscription-token rotate: store token: %v\n", err)
		return exitFailure
	}
	if jsonOutput {
		if err := writeJSON(stdout, map[string]any{"subscription_token": token}); err != nil {
			fmt.Fprintf(stderr, "subfusion subscription-token rotate: encode result: %v\n", err)
			return exitFailure
		}
		return exitOK
	}
	fmt.Fprintln(stdout, token)
	return exitOK
}

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"subfusion/internal/auth"
	"subfusion/internal/store"
)

// runAdmin implements `subfusion admin set-password`. The password is read from
// stdin (never argv), stored as an Argon2id hash and invalidates every session.
func runAdmin(args []string, stdout, stderr io.Writer, env []string) int {
	if len(args) == 0 || args[0] != "set-password" {
		fmt.Fprintln(stderr, "subfusion admin: expected subcommand set-password")
		return exitUsage
	}
	fs := flag.NewFlagSet("admin set-password", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		dataDir    string
		jsonOutput bool
	)
	fs.StringVar(&dataDir, "data-dir", "", "data directory")
	fs.BoolVar(&jsonOutput, "json", false, "machine-readable output")
	if err := fs.Parse(args[1:]); err != nil {
		return usageError(stderr, "admin set-password", err.Error())
	}
	if fs.NArg() > 0 {
		return usageError(stderr, "admin set-password", "unexpected argument "+fs.Arg(0))
	}
	database, err := openExistingDatabase(dataDirFromArgs(dataDir, env))
	if err != nil {
		if errors.Is(err, errDatabaseMissing) {
			fmt.Fprintf(stderr, "subfusion admin set-password: %v\n", err)
			return exitNotFound
		}
		fmt.Fprintf(stderr, "subfusion admin set-password: open database: %v\n", err)
		return exitFailure
	}
	defer database.Close()

	if _, err := database.GetAdminPasswordHash(context.Background()); err != nil {
		fmt.Fprintf(stderr, "subfusion admin set-password: read admin account: %v\n", err)
		if errors.Is(err, store.ErrNotFound) {
			return exitNotFound
		}
		return exitFailure
	}

	password, err := readPassword(stderr)
	if err != nil {
		return usageError(stderr, "admin set-password", err.Error())
	}
	if err := auth.ValidatePasswordPolicy(password); err != nil {
		fmt.Fprintf(stderr, "subfusion admin set-password: %v\n", err)
		return exitValidation
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion admin set-password: hash password: %v\n", err)
		return exitFailure
	}
	if err := database.SetAdminPasswordHash(context.Background(), hash); err != nil {
		fmt.Fprintf(stderr, "subfusion admin set-password: store password: %v\n", err)
		return exitFailure
	}
	if err := database.DeleteAllSessions(context.Background()); err != nil {
		fmt.Fprintf(stderr, "subfusion admin set-password: invalidate sessions: %v\n", err)
		return exitFailure
	}
	if jsonOutput {
		if err := writeJSON(stdout, map[string]any{"status": "ok"}); err != nil {
			fmt.Fprintf(stderr, "subfusion admin set-password: encode result: %v\n", err)
			return exitFailure
		}
		return exitOK
	}
	fmt.Fprintln(stdout, "admin password updated; all sessions invalidated")
	return exitOK
}

// readPassword reads one line from stdin without ever accepting it as an
// argument. A terminal prompt is written to stderr so piping still works.
func readPassword(stderr io.Writer) (string, error) {
	reader := stdinReader
	if reader == nil {
		reader = os.Stdin
	}
	if file, ok := reader.(*os.File); ok {
		if info, err := file.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(stderr, "New admin password: ")
		}
	}
	buffered := bufio.NewReader(reader)
	line, err := buffered.ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no password provided on stdin")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

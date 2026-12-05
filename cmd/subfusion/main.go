// Command subfusion is the single runtime binary: it serves the admin API, the
// subscription/provider endpoints and the static SPA, and owns process-level
// shutdown.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"subfusion/internal/auth"
	"subfusion/internal/config"
	"subfusion/internal/domain"
	"subfusion/internal/server"
	"subfusion/internal/store"
	"subfusion/internal/version"
)

const usage = `SubFusion — fuse airport mihomo configurations with user routing.

Usage:
  subfusion serve [--config path] [--listen addr] [--data-dir dir] [--web-dir dir]
  subfusion build -p bundle.yaml -o config.yaml [--validate]
  subfusion validate -f config.yaml [--mihomo path] [--geodata dir]
  subfusion import-ini --entry main.ini [-o routing.yaml]
  subfusion admin set-password [--data-dir dir]
  subfusion subscription-token rotate [--data-dir dir]
  subfusion --version

Exit codes: 0 success, 1 failure, 2 usage error, 3 validation failure,
4 not found or not initialized, 5 authentication failure.
`

// command describes one CLI subcommand; unimplemented commands stay registered
// with a clear error instead of disappearing from the interface.
type command struct {
	name        string
	synopsis    string
	implemented bool
}

var commands = []command{
	{"serve", "subfusion serve [--config path] [--listen addr] [--data-dir dir] [--web-dir dir]", true},
	{"build", "subfusion build -p bundle.yaml -o config.yaml [--validate] [--mihomo path] [--public-base-url url]", false},
	{"validate", "subfusion validate -f config.yaml [--mihomo path] [--geodata dir]", false},
	{"import-ini", "subfusion import-ini --entry main.ini [--layer overrides.ini] [--import-root dir] [-o routing.yaml]", false},
	{"admin", "subfusion admin set-password [--data-dir dir]", false},
	{"subscription-token", "subfusion subscription-token rotate [--data-dir dir]", false},
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Environ()))
}

// run dispatches one CLI invocation. It returns the process exit code and is the
// single testable entry point for command-line behavior.
func run(args []string, stdout, stderr io.Writer, env []string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "--version", "-version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "--help", "-h", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}

	cmd := findCommand(args[0])
	if cmd == nil {
		fmt.Fprintf(stderr, "subfusion: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	rest := args[1:]
	for _, arg := range rest {
		switch arg {
		case "--version", "-version":
			fmt.Fprintln(stdout, version.String())
			return 0
		case "--help", "-h":
			fmt.Fprintln(stdout, cmd.synopsis)
			return 0
		}
	}
	if !cmd.implemented {
		fmt.Fprintf(stderr, "subfusion: %s: not implemented yet\n", cmd.name)
		return 1
	}
	return runServe(rest, stderr, env)
}

func findCommand(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}

// errNotInitialized maps a first-start failure to exit code 4.
var errNotInitialized = errors.New("not initialized")

// runServe loads the startup configuration, opens the database, initializes
// first-start state and serves HTTP until SIGINT/SIGTERM.
func runServe(args []string, stderr io.Writer, env []string) int {
	app, err := config.Load(args, env)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion serve: %v\n", err)
		if errors.Is(err, config.ErrUsage) {
			return 2
		}
		return 1
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := serve(app, logger); err != nil {
		if errors.Is(err, errNotInitialized) {
			logger.Error("startup failed", "error", err)
			return 4
		}
		logger.Error("server stopped with error", "error", err)
		return 1
	}
	return 0
}

// serve wires storage, authentication and HTTP around the resolved startup
// configuration. It returns after a graceful shutdown triggered by a signal.
func serve(app config.App, logger *slog.Logger) error {
	ctx := context.Background()
	paths, err := prepareDataDir(app.DataDir)
	if err != nil {
		return err
	}
	database, err := store.Open(paths.database)
	if err != nil {
		return err
	}
	defer func() {
		if err := database.Close(); err != nil {
			logger.Error("closing database", "error", err)
		}
	}()
	if err := database.Migrate(ctx); err != nil {
		return err
	}
	if err := initializeData(ctx, database, app.AdminInit); err != nil {
		return err
	}
	if info, err := os.Stat(app.WebDir); err != nil || !info.IsDir() {
		logger.Warn("static web directory is unavailable; admin UI disabled", "web_dir", app.WebDir)
	}

	srv := &server.Server{WebDir: app.WebDir, Logger: logger}
	httpServer := &http.Server{
		Addr:              app.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", app.Listen)
		errCh <- httpServer.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)
	case sig := <-signals:
		logger.Info("shutting down", "signal", sig.String())
		shutdownCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}
}

// dataPaths are the directories described by docs/design/storage.md.
type dataPaths struct {
	database string
	imports  string
	tmp      string
}

// prepareDataDir creates the data tree with service-account-only permissions.
func prepareDataDir(dataDir string) (dataPaths, error) {
	root := filepath.Clean(dataDir)
	paths := dataPaths{
		database: filepath.Join(root, "app.db"),
		imports:  filepath.Join(root, "imports"),
		tmp:      filepath.Join(root, "tmp"),
	}
	for _, dir := range []string{root, paths.imports, paths.tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return dataPaths{}, fmt.Errorf("create data directory %q: %w", dir, err)
		}
	}
	return paths, nil
}

// initializeData performs first-start initialization: create the single admin
// account from the environment-provided password when absent, and generate the
// instance-wide subscription token when the settings row is missing. Subsequent
// starts leave both untouched.
func initializeData(ctx context.Context, database *store.DB, adminPassword string) error {
	_, err := database.GetAdminPasswordHash(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if adminPassword == "" {
			return fmt.Errorf("%w: first start requires SUBFUSION_ADMIN_PASSWORD to create the admin account", errNotInitialized)
		}
		if err := auth.ValidatePasswordPolicy(adminPassword); err != nil {
			return fmt.Errorf("initial admin password: %w", err)
		}
		hash, err := auth.HashPassword(adminPassword)
		if err != nil {
			return fmt.Errorf("hash initial admin password: %w", err)
		}
		if err := database.SetAdminPasswordHash(ctx, hash); err != nil {
			return err
		}
	case err != nil:
		return err
	}

	settings, err := database.GetSettings(ctx)
	if err != nil {
		return err
	}
	if settings.SubscriptionToken == "" {
		token, err := auth.NewToken()
		if err != nil {
			return err
		}
		settings.SubscriptionToken = domain.SubscriptionToken(token)
		if err := database.PutSettings(ctx, settings); err != nil {
			return err
		}
	}
	return nil
}

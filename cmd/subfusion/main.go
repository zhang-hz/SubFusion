// Command subfusion is the single runtime binary: it serves the admin API, the
// subscription/provider endpoints and the static SPA, and owns process-level
// shutdown. It also provides the documented build/validate/import-ini/admin
// subcommands; commands whose generation engine is not wired report an explicit
// failure instead of pretending to succeed.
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

	"subfusion/internal/app"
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
  subfusion build -p bundle.yaml -o config.yaml [--validate] [--mihomo path] [--geodata dir] [--public-base-url url]
  subfusion validate -f config.yaml [--mihomo path] [--geodata dir]
  subfusion import-ini --entry main.ini [--layer overrides.ini]... [--file path=local.ini]... [--zip bundle.zip] [--url URL]... [--import-root dir] [--github-mirror url] [-o routing.yaml]
  subfusion admin set-password [--data-dir dir]
  subfusion subscription-token rotate [--data-dir dir]
  subfusion healthcheck [--json]
  subfusion --version

All commands accept --help and --version and support --json for machine-readable
results. Exit codes: 0 success, 1 failure, 2 usage error, 3 validation failure,
4 not found or not initialized, 5 authentication failure.
`

// command describes one CLI subcommand.
type command struct {
	name     string
	synopsis string
	run      func(args []string, stdout, stderr io.Writer, env []string) int
}

var commands = []command{
	{"serve", "subfusion serve [--config path] [--listen addr] [--data-dir dir] [--web-dir dir]", runServe},
	{"build", "subfusion build -p bundle.yaml -o config.yaml [--validate] [--mihomo path] [--geodata dir] [--public-base-url url] [--json]", runBuild},
	{"validate", "subfusion validate -f config.yaml [--mihomo path] [--geodata dir] [--json]", runValidate},
	{"import-ini", "subfusion import-ini --entry main.ini [--url URL]... [--import-root dir] [--github-mirror url] [-o routing.yaml] [--json]", runImportINI},
	{"admin", "subfusion admin set-password [--data-dir dir] [--json]", runAdmin},
	{"subscription-token", "subfusion subscription-token rotate [--data-dir dir] [--json]", runSubscriptionToken},
	{"healthcheck", "subfusion healthcheck [--json]  (GET SUBFUSION_HEALTH_URL, default http://127.0.0.1:8080/healthz)", runHealthcheck},
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Environ()))
}

// run dispatches one CLI invocation. It returns the process exit code and is the
// single testable entry point for command-line behavior.
func run(args []string, stdout, stderr io.Writer, env []string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "--version", "-version":
		fmt.Fprintln(stdout, version.String())
		return exitOK
	case "--help", "-h", "help":
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	cmd := findCommand(args[0])
	if cmd == nil {
		fmt.Fprintf(stderr, "subfusion: unknown command %q\n\n%s", args[0], usage)
		return exitUsage
	}
	rest := args[1:]
	for _, arg := range rest {
		switch arg {
		case "--version", "-version":
			fmt.Fprintln(stdout, version.String())
			return exitOK
		case "--help", "-h":
			fmt.Fprintln(stdout, cmd.synopsis)
			return exitOK
		}
	}
	return cmd.run(rest, stdout, stderr, env)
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
func runServe(args []string, stdout, stderr io.Writer, env []string) int {
	_ = stdout
	startup, err := config.Load(args, env)
	if err != nil {
		fmt.Fprintf(stderr, "subfusion serve: %v\n", err)
		if errors.Is(err, config.ErrUsage) {
			return exitUsage
		}
		return exitFailure
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := serve(startup, logger); err != nil {
		if errors.Is(err, errNotInitialized) {
			logger.Error("startup failed", "error", err)
			return exitNotFound
		}
		logger.Error("server stopped with error", "error", err)
		return exitFailure
	}
	return exitOK
}

// serve wires storage, authentication, use-case services and HTTP around the
// resolved startup configuration. It returns after a graceful shutdown
// triggered by a signal.
func serve(startup config.App, logger *slog.Logger) error {
	ctx := context.Background()
	paths, err := prepareDataDir(startup.DataDir)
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
	if err := initializeData(ctx, database, startup.AdminInit); err != nil {
		return err
	}
	if info, err := os.Stat(startup.WebDir); err != nil || !info.IsDir() {
		logger.Warn("static web directory is unavailable; admin UI disabled", "web_dir", startup.WebDir)
	}
	authService := auth.New(database)
	service, err := app.New(app.Deps{
		Store:         database,
		Auth:          authService,
		Fetcher:       app.NewStoreFetcher(database),
		Parser:        app.NewSourceParser(),
		Generator:     app.NewFusionGenerator(),
		Validator:     app.NewSettingsValidator(database, paths.tmp),
		Importer:      app.NewLegacyINIImporter(),
		GroupTester:   app.NewGroupTester(),
		RoutingParser: app.NewRoutingParser(),
	})
	if err != nil {
		return err
	}
	logger.Info("generation pipeline wired", "data_dir", startup.DataDir)

	srv := &server.Server{WebDir: startup.WebDir, Logger: logger, App: service, Auth: authService}
	httpServer := &http.Server{
		Addr:              startup.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", startup.Listen)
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

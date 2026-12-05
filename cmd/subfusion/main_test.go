package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"subfusion/internal/auth"
	"subfusion/internal/config"
	"subfusion/internal/store"
)

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut, nil)
	return code, out.String(), errOut.String()
}

func TestRunVersionAndHelp(t *testing.T) {
	code, stdout, stderr := runCLI(t, "--version")
	if code != 0 || !strings.Contains(stdout, "subfusion") || stderr != "" {
		t.Fatalf("--version = %d %q %q", code, stdout, stderr)
	}
	code, stdout, _ = runCLI(t, "--help")
	if code != 0 || !strings.Contains(stdout, "Usage:") || !strings.Contains(stdout, "subfusion serve") {
		t.Fatalf("--help = %d %q", code, stdout)
	}
	// Every command supports --help and --version.
	code, stdout, _ = runCLI(t, "serve", "--help")
	if code != 0 || !strings.Contains(stdout, "subfusion serve") {
		t.Fatalf("serve --help = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "build", "--version")
	if code != 0 || !strings.Contains(stdout, "subfusion") {
		t.Fatalf("build --version = %d %q", code, stdout)
	}
}

func TestRunUsageErrors(t *testing.T) {
	code, _, stderr := runCLI(t)
	if code != 2 || !strings.Contains(stderr, "Usage:") {
		t.Fatalf("no args = %d %q", code, stderr)
	}
	code, _, stderr = runCLI(t, "unknown-command")
	if code != 2 || !strings.Contains(stderr, "unknown command") {
		t.Fatalf("unknown command = %d %q", code, stderr)
	}
	if code, _, _ := runCLI(t, "serve", "--not-a-flag"); code != 2 {
		t.Fatalf("unknown serve flag = %d, want 2", code)
	}
}

func TestRunUnimplementedCommands(t *testing.T) {
	for _, name := range []string{"build", "validate", "import-ini", "admin", "subscription-token"} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, name)
			if code != 1 || stdout != "" {
				t.Fatalf("%s = %d stdout=%q", name, code, stdout)
			}
			if !strings.Contains(stderr, name) || !strings.Contains(stderr, "not implemented yet") {
				t.Fatalf("%s stderr = %q", name, stderr)
			}
		})
	}
}

func TestRunServeRejectsBadConfiguration(t *testing.T) {
	if code, _, _ := runCLI(t, "serve", "--listen", "not-an-address"); code != 1 {
		t.Fatalf("serve with invalid listen = %d, want 1", code)
	}
	missing := filepath.Join(t.TempDir(), "absent.yaml")
	if code, _, stderr := runCLI(t, "serve", "--config", missing); code != 1 || !strings.Contains(stderr, missing) {
		t.Fatalf("serve with missing config = %d %q", code, stderr)
	}
}

func TestPrepareDataDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	paths, err := prepareDataDir(root)
	if err != nil {
		t.Fatalf("prepareDataDir: %v", err)
	}
	if paths.database != filepath.Join(root, "app.db") {
		t.Fatalf("database path = %q", paths.database)
	}
	for _, dir := range []string{root, paths.imports, paths.tmp} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("directory %q missing: %v", dir, err)
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Fatalf("directory %q permissions = %04o, want owner-only", dir, perm)
		}
	}
}

func openRuntimeDB(t *testing.T, dir string) *store.DB {
	t.Helper()
	database, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	return database
}

func TestInitializeData(t *testing.T) {
	ctx := context.Background()
	const adminPassword = "a sufficiently long admin password"

	t.Run("first start requires password", func(t *testing.T) {
		database := openRuntimeDB(t, t.TempDir())
		err := initializeData(ctx, database, "")
		if !errors.Is(err, errNotInitialized) {
			t.Fatalf("initializeData without password = %v, want errNotInitialized", err)
		}
	})

	t.Run("weak initial password rejected", func(t *testing.T) {
		database := openRuntimeDB(t, t.TempDir())
		if err := initializeData(ctx, database, "short"); !errors.Is(err, auth.ErrWeakPassword) {
			t.Fatalf("initializeData weak password = %v, want ErrWeakPassword", err)
		}
	})

	t.Run("creates admin and token once", func(t *testing.T) {
		database := openRuntimeDB(t, t.TempDir())
		if err := initializeData(ctx, database, adminPassword); err != nil {
			t.Fatalf("initializeData: %v", err)
		}
		hash, err := database.GetAdminPasswordHash(ctx)
		if err != nil {
			t.Fatalf("GetAdminPasswordHash: %v", err)
		}
		ok, err := auth.Verify(hash, adminPassword)
		if err != nil || !ok {
			t.Fatalf("stored admin hash does not verify: %v, %v", ok, err)
		}
		settings, err := database.GetSettings(ctx)
		if err != nil {
			t.Fatalf("GetSettings: %v", err)
		}
		if len(settings.SubscriptionToken) < 32 {
			t.Fatalf("subscription token = %q, want a random token", settings.SubscriptionToken)
		}
		firstToken := settings.SubscriptionToken

		// Restart with the same data directory: existing admin and token survive.
		if err := initializeData(ctx, database, ""); err != nil {
			t.Fatalf("second initializeData: %v", err)
		}
		settings, err = database.GetSettings(ctx)
		if err != nil {
			t.Fatalf("GetSettings: %v", err)
		}
		if settings.SubscriptionToken != firstToken {
			t.Fatalf("subscription token rotated on restart")
		}
	})
}

func TestRunServeConfigLoadingUsesEnvironment(t *testing.T) {
	// Serve would block on a successful load, so this exercises the failure path
	// with an environment-provided configuration file that violates the schema.
	path := filepath.Join(t.TempDir(), "subfusion.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nunknown_field: true\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	var out, errOut bytes.Buffer
	code := run([]string{"serve"}, &out, &errOut, []string{config.EnvConfig + "=" + path})
	if code != 1 || !strings.Contains(errOut.String(), "unknown_field") {
		t.Fatalf("serve with invalid config = %d %q", code, errOut.String())
	}
}

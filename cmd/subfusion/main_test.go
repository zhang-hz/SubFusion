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

func TestRunCommandUsageErrors(t *testing.T) {
	cases := [][]string{
		{"build"},
		{"validate"},
		{"import-ini"},
		{"admin"},
		{"admin", "unknown"},
		{"subscription-token"},
		{"subscription-token", "unknown"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, args...)
			if code != 2 || stdout != "" {
				t.Fatalf("%v = %d stdout=%q stderr=%q", args, code, stdout, stderr)
			}
			if stderr == "" {
				t.Fatalf("%v produced no usage error", args)
			}
		})
	}
}

func TestRunCommandsUseRealGenerationCore(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.ini")
	if err := os.WriteFile(entry, []byte("[custom]\n"+
		"custom_proxy_group=Proxy`select`.*\n"+
		"enable_rule_generator=false\n"), 0o600); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	bundlePath := filepath.Join(dir, "bundle.yaml")
	bundle := `version: 1
kind: bundle
sources:
  - version: 1
    id: vpn1
    name: VPN1
    url: https://example.test/sub
routings:
  - id: rt
    model: |
      version: 1
      groups: []
      rules: []
profile:
  version: 1
  id: build
  name: build
  source_ids: [vpn1]
  routing_id: rt
  output:
    mode: inline
`
	if err := os.WriteFile(bundlePath, []byte(bundle), 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	routingPath := filepath.Join(dir, "routing.yaml")
	configPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(configPath, []byte("Proxy:\n  - {name: legacy}\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// build runs the real fetch/parse/fusion pipeline: the unreachable source is
	// a real fetch diagnostic, not a not-wired failure.
	code, _, stderr := runCLI(t, "build", "-p", bundlePath, "-o", filepath.Join(dir, "out.yaml"))
	if code != 3 || !strings.Contains(stderr, "SRC_FETCH") {
		t.Fatalf("build = %d stderr=%q", code, stderr)
	}

	// validate runs the real internal validator before the mihomo binary.
	code, _, stderr = runCLI(t, "validate", "-f", configPath)
	if code != 3 || !strings.Contains(stderr, "CFG_LEGACY_KEY") {
		t.Fatalf("validate = %d stderr=%q", code, stderr)
	}

	// import-ini runs the real INI importer and writes a native routing model.
	code, stdout, stderr := runCLI(t, "import-ini", "--entry", entry, "--import-root", dir, "-o", routingPath)
	if code != 0 || !strings.Contains(stdout, "wrote") {
		t.Fatalf("import-ini = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	model, err := os.ReadFile(routingPath)
	if err != nil {
		t.Fatalf("read routing output: %v", err)
	}
	if !strings.Contains(string(model), "version: 1") || !strings.Contains(string(model), "Proxy") {
		t.Fatalf("routing output = %q", model)
	}
}

func TestRunBuildInlineBundle(t *testing.T) {
	dir := t.TempDir()
	bundlePath := filepath.Join(dir, "bundle.yaml")
	bundle := `version: 1
kind: bundle
sources:
  - version: 1
    id: vpn1
    name: VPN1
    format: yaml
    content: |
      proxies:
        - {name: "香港 01", type: anytls, server: node.example.test, port: 443}
routings:
  - id: rt
    model: |
      version: 1
      groups:
        - name: Proxy
          type: select
          members:
            - {all: true}
      rules:
        - "MATCH,Proxy"
profile:
  version: 1
  id: build
  name: build
  source_ids: [vpn1]
  routing_id: rt
  output:
    mode: inline
`
	if err := os.WriteFile(bundlePath, []byte(bundle), 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	outputPath := filepath.Join(dir, "config.yaml")
	code, stdout, stderr := runCLI(t, "build", "-p", bundlePath, "-o", outputPath)
	if code != 0 || !strings.Contains(stdout, "wrote") {
		t.Fatalf("build = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	config, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	for _, fragment := range []string{"proxies:", "[VPN1] 香港 01", "proxy-groups:", "MATCH,Proxy"} {
		if !strings.Contains(string(config), fragment) {
			t.Fatalf("config does not contain %q:\n%s", fragment, config)
		}
	}
}

func TestRunBuildInputErrors(t *testing.T) {
	dir := t.TempDir()
	notFound := filepath.Join(dir, "missing.yaml")
	code, _, stderr := runCLI(t, "build", "-p", notFound, "-o", filepath.Join(dir, "out.yaml"))
	if code != 4 || !strings.Contains(stderr, "read bundle") {
		t.Fatalf("missing bundle = %d %q", code, stderr)
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte("version: 1\nkind: bundle\nunknown: true\n"), 0o600); err != nil {
		t.Fatalf("write bad bundle: %v", err)
	}
	code, _, stderr = runCLI(t, "build", "-p", badPath, "-o", filepath.Join(dir, "out.yaml"))
	if code != 3 || !strings.Contains(stderr, "bundle") {
		t.Fatalf("invalid bundle = %d %q", code, stderr)
	}
}

func TestRunValidateInputErrors(t *testing.T) {
	dir := t.TempDir()
	code, _, stderr := runCLI(t, "validate", "-f", filepath.Join(dir, "missing.yaml"))
	if code != 4 || !strings.Contains(stderr, "read") {
		t.Fatalf("missing config = %d %q", code, stderr)
	}
}

func TestRunImportINIInputErrors(t *testing.T) {
	dir := t.TempDir()
	code, _, stderr := runCLI(t, "import-ini", "--entry", filepath.Join(dir, "missing.ini"))
	if code != 4 || !strings.Contains(stderr, "read entry") {
		t.Fatalf("missing entry = %d %q", code, stderr)
	}
	// Paths escaping the import root are rejected.
	outside := filepath.Join(t.TempDir(), "outside.ini")
	if err := os.WriteFile(outside, []byte("[custom]\n"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	code, _, stderr = runCLI(t, "import-ini", "--entry", outside, "--import-root", dir)
	if code != 4 || !strings.Contains(stderr, "escapes the import root") {
		t.Fatalf("escaping entry = %d %q", code, stderr)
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

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "subfusion.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func missingPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "absent.yaml")
}

func TestLoadDefaults(t *testing.T) {
	app, err := load(nil, nil, missingPath(t))
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if app.Listen != "127.0.0.1:8080" || app.DataDir != "/data" || app.WebDir != "./web" {
		t.Fatalf("unexpected defaults: %+v", app)
	}
	if app.Version != 1 {
		t.Fatalf("version = %d, want 1", app.Version)
	}
}

func TestLoadPriority(t *testing.T) {
	path := writeConfig(t, "version: 1\nlisten: 127.0.0.1:1111\ndata_dir: /from-file\nweb_dir: /file-web\n")

	// File over defaults.
	app, err := load([]string{"--config", path}, nil, missingPath(t))
	if err != nil {
		t.Fatalf("load file: %v", err)
	}
	if app.Listen != "127.0.0.1:1111" || app.DataDir != "/from-file" || app.WebDir != "/file-web" {
		t.Fatalf("file values not applied: %+v", app)
	}

	// Environment over file.
	env := []string{
		"SUBFUSION_LISTEN=127.0.0.1:2222",
		"SUBFUSION_DATA_DIR=/from-env",
		"SUBFUSION_WEB_DIR=/env-web",
		"SUBFUSION_CONFIG=" + path,
	}
	app, err = load(nil, env, missingPath(t))
	if err != nil {
		t.Fatalf("load env: %v", err)
	}
	if app.Listen != "127.0.0.1:2222" || app.DataDir != "/from-env" || app.WebDir != "/env-web" {
		t.Fatalf("env values not applied over file: %+v", app)
	}

	// Command line over environment.
	app, err = load([]string{"--listen", "127.0.0.1:3333", "--web-dir", "/flag-web"}, env, missingPath(t))
	if err != nil {
		t.Fatalf("load flags: %v", err)
	}
	if app.Listen != "127.0.0.1:3333" || app.WebDir != "/flag-web" {
		t.Fatalf("flag values not applied over env: %+v", app)
	}
	if app.DataDir != "/from-env" {
		t.Fatalf("unset flag should keep env value, got %q", app.DataDir)
	}
}

func TestLoadImplicitMissingDefaultIsIgnored(t *testing.T) {
	app, err := load(nil, nil, missingPath(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if app.Listen != "127.0.0.1:8080" {
		t.Fatalf("unexpected listen: %q", app.Listen)
	}
}

func TestLoadExplicitMissingFileFails(t *testing.T) {
	path := missingPath(t)
	_, err := load([]string{"--config", path}, nil, missingPath(t))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), path) {
		t.Fatalf("load() = %v, want ErrInvalid mentioning %s", err, path)
	}

	_, err = load(nil, []string{EnvConfig + "=" + path}, missingPath(t))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("env config path load() = %v, want ErrInvalid", err)
	}
}

func TestLoadStrictFileParsing(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{"unknown field", "version: 1\nadmin_password: hunter2\n", "field admin_password not found"},
		{"duplicate key", "version: 1\nlisten: 127.0.0.1:1111\nlisten: 127.0.0.1:2222\n", "already defined"},
		{"multiple documents", "version: 1\n---\nversion: 1\n", "multiple YAML documents"},
		{"empty document", "", "empty"},
		{"unsupported version", "version: 7\n", "unsupported version"},
		{"wrong version type", "version: one\n", "cannot unmarshal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			_, err := load([]string{"--config", path}, nil, missingPath(t))
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("load() = %v, want ErrInvalid containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadInvalidListen(t *testing.T) {
	for _, listen := range []string{"", "127.0.0.1", "127.0.0.1:notaport", "127.0.0.1:70000"} {
		t.Run(listen, func(t *testing.T) {
			_, err := load([]string{"--listen", listen}, nil, missingPath(t))
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("load(--listen %q) = %v, want ErrInvalid", listen, err)
			}
		})
	}
}

func TestLoadUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"--unknown"}, {"extra-positional"}} {
		if _, err := load(args, nil, missingPath(t)); !errors.Is(err, ErrUsage) {
			t.Fatalf("load(%v) = %v, want ErrUsage", args, err)
		}
	}
}

func TestLoadAdminPasswordOnlyFromEnvironment(t *testing.T) {
	app, err := load(nil, []string{EnvAdminPassword + "=secret-value"}, missingPath(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if app.AdminInit != "secret-value" {
		t.Fatalf("AdminInit = %q, want environment value", app.AdminInit)
	}

	path := writeConfig(t, "version: 1\nadmin_password: nope\n")
	if _, err := load([]string{"--config", path}, nil, missingPath(t)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("config file accepted admin password: %v", err)
	}
}

func TestLoadConfigPathFromEnvironment(t *testing.T) {
	path := writeConfig(t, "version: 1\nlisten: 127.0.0.1:4444\n")
	app, err := load(nil, []string{EnvConfig + "=" + path}, missingPath(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if app.Listen != "127.0.0.1:4444" {
		t.Fatalf("listen = %q, want file value", app.Listen)
	}
	if app.ConfigPath != path {
		t.Fatalf("ConfigPath = %q, want %q", app.ConfigPath, path)
	}
}

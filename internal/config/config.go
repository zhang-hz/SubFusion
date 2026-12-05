// Package config loads SubFusion's startup configuration. It covers only the
// process-level settings (listen address, data directory, static web directory);
// runtime settings live in SQLite and are managed through the admin API.
package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// CurrentVersion is the only supported startup configuration version.
	CurrentVersion = 1
	// DefaultPath is the startup configuration path used when neither
	// --config nor SUBFUSION_CONFIG is set.
	DefaultPath = "/etc/subfusion/subfusion.yaml"
)

// Environment variable names. The admin password is read only from the
// environment and never from a configuration file.
const (
	EnvConfig        = "SUBFUSION_CONFIG"
	EnvListen        = "SUBFUSION_LISTEN"
	EnvDataDir       = "SUBFUSION_DATA_DIR"
	EnvWebDir        = "SUBFUSION_WEB_DIR"
	EnvAdminPassword = "SUBFUSION_ADMIN_PASSWORD"
)

var (
	// ErrUsage marks command line parsing failures; callers map it to exit code 2.
	ErrUsage = errors.New("invalid command line")
	// ErrInvalid marks an unreadable or invalid startup configuration.
	ErrInvalid = errors.New("invalid startup configuration")
)

// App is the resolved startup configuration. Priority is command line >
// environment > configuration file > defaults.
type App struct {
	Listen     string
	DataDir    string
	WebDir     string
	AdminInit  string
	ConfigPath string
	Version    int
}

// Default returns the documented default startup configuration.
func Default() App {
	return App{
		Version:    CurrentVersion,
		Listen:     "127.0.0.1:8080",
		DataDir:    "/data",
		WebDir:     "./web",
		ConfigPath: DefaultPath,
	}
}

// Load resolves the startup configuration from command line arguments (without
// the program name and subcommand) and environment entries in os.Environ form.
func Load(args []string, env []string) (App, error) {
	return load(args, env, DefaultPath)
}

// load is Load with the implicit configuration path injected so tests can run
// hermetically without depending on the host's /etc contents.
func load(args []string, env []string, defaultPath string) (App, error) {
	envMap := environment(env)

	var (
		flagConfig string
		flagListen string
		flagData   string
		flagWeb    string
	)
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&flagConfig, "config", "", "path to the startup configuration file")
	fs.StringVar(&flagListen, "listen", "", "HTTP listen address")
	fs.StringVar(&flagData, "data-dir", "", "data directory")
	fs.StringVar(&flagWeb, "web-dir", "", "static web directory")
	if err := fs.Parse(args); err != nil {
		return App{}, fmt.Errorf("%w: %v", ErrUsage, err)
	}
	if fs.NArg() > 0 {
		return App{}, fmt.Errorf("%w: unexpected argument %q", ErrUsage, fs.Arg(0))
	}
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	app := Default()

	// Configuration file path: --config > SUBFUSION_CONFIG > default path.
	path := defaultPath
	explicit := false
	if set["config"] {
		path, explicit = flagConfig, true
	} else if v, ok := envMap[EnvConfig]; ok {
		path, explicit = v, true
	}
	if strings.TrimSpace(path) == "" {
		return App{}, fmt.Errorf("%w: configuration file path must not be empty", ErrInvalid)
	}
	app.ConfigPath = path
	file, err := loadFile(path, explicit)
	if err != nil {
		return App{}, err
	}
	if file.Version != nil {
		app.Version = *file.Version
	}
	if file.Listen != nil {
		app.Listen = *file.Listen
	}
	if file.DataDir != nil {
		app.DataDir = *file.DataDir
	}
	if file.WebDir != nil {
		app.WebDir = *file.WebDir
	}

	// Environment overrides the file.
	if v, ok := envMap[EnvListen]; ok {
		app.Listen = v
	}
	if v, ok := envMap[EnvDataDir]; ok {
		app.DataDir = v
	}
	if v, ok := envMap[EnvWebDir]; ok {
		app.WebDir = v
	}
	// Command line overrides the environment.
	if set["listen"] {
		app.Listen = flagListen
	}
	if set["data-dir"] {
		app.DataDir = flagData
	}
	if set["web-dir"] {
		app.WebDir = flagWeb
	}
	if v, ok := envMap[EnvAdminPassword]; ok {
		app.AdminInit = v
	}

	if app.Version != CurrentVersion {
		return App{}, fmt.Errorf("%w: unsupported version %d (supported: %d)", ErrInvalid, app.Version, CurrentVersion)
	}
	if err := validate(&app); err != nil {
		return App{}, err
	}
	return app, nil
}

// fileConfig is the strict wire form of the startup configuration file. Pointer
// fields distinguish "absent" from an explicit zero value so defaults and
// lower-priority sources keep working.
type fileConfig struct {
	Version *int    `yaml:"version"`
	Listen  *string `yaml:"listen"`
	DataDir *string `yaml:"data_dir"`
	WebDir  *string `yaml:"web_dir"`
}

func loadFile(path string, explicit bool) (fileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return fileConfig{}, nil
		}
		return fileConfig{}, fmt.Errorf("%w: read %s: %v", ErrInvalid, path, err)
	}
	var cfg fileConfig
	if err := decodeStrict(data, &cfg); err != nil {
		return fileConfig{}, fmt.Errorf("%w: %s: %v", ErrInvalid, path, err)
	}
	return cfg, nil
}

// decodeStrict rejects unknown fields, duplicate keys, empty documents and
// multi-document streams. Startup configuration is a single strict document.
func decodeStrict(data []byte, dst any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("configuration document is empty")
		}
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return fmt.Errorf("trailing document: %v", err)
		}
		return errors.New("multiple YAML documents are not supported")
	}
	return nil
}

// validate checks and normalizes the resolved startup configuration.
func validate(app *App) error {
	app.Listen = strings.TrimSpace(app.Listen)
	if app.Listen == "" {
		return fmt.Errorf("%w: listen must not be empty", ErrInvalid)
	}
	_, port, err := net.SplitHostPort(app.Listen)
	if err != nil {
		return fmt.Errorf("%w: listen %q is not a host:port address: %v", ErrInvalid, app.Listen, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("%w: listen %q has an invalid port", ErrInvalid, app.Listen)
	}
	if app.DataDir = strings.TrimSpace(app.DataDir); app.DataDir == "" {
		return fmt.Errorf("%w: data_dir must not be empty", ErrInvalid)
	}
	if app.WebDir = strings.TrimSpace(app.WebDir); app.WebDir == "" {
		return fmt.Errorf("%w: web_dir must not be empty", ErrInvalid)
	}
	return nil
}

// environment indexes KEY=VALUE entries, keeping the last occurrence so
// duplicated process environment entries resolve like os.Getenv does.
func environment(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		m[key] = value
	}
	return m
}

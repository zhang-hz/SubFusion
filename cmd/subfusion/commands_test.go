package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"subfusion/internal/auth"
	"subfusion/internal/store"
)

// initTestDataDir creates an initialized data directory with an admin account.
func initTestDataDir(t *testing.T, password string) string {
	t.Helper()
	dataDir := t.TempDir()
	database, err := store.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := database.SetAdminPasswordHash(context.Background(), hash); err != nil {
		t.Fatalf("SetAdminPasswordHash: %v", err)
	}
	return dataDir
}

// setStdin installs a scripted password source for one test.
func setStdin(t *testing.T, content string) {
	t.Helper()
	previous := stdinReader
	stdinReader = strings.NewReader(content)
	t.Cleanup(func() { stdinReader = previous })
}

func TestAdminSetPassword(t *testing.T) {
	dataDir := initTestDataDir(t, "initial admin password")
	const newPassword = "a brand new long password"
	setStdin(t, newPassword+"\n")

	code, stdout, stderr := runCLI(t, "admin", "set-password", "--data-dir", dataDir, "--json")
	if code != 0 {
		t.Fatalf("admin set-password = %d stderr=%q", code, stderr)
	}
	var result map[string]string
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode json output %q: %v", stdout, err)
	}
	if result["status"] != "ok" {
		t.Fatalf("result = %v", result)
	}

	database, err := store.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	hash, err := database.GetAdminPasswordHash(context.Background())
	if err != nil {
		t.Fatalf("GetAdminPasswordHash: %v", err)
	}
	if ok, err := auth.Verify(hash, newPassword); err != nil || !ok {
		t.Fatalf("stored hash does not verify new password: %v %v", ok, err)
	}
	if ok, _ := auth.Verify(hash, "initial admin password"); ok {
		t.Fatalf("old password still verifies")
	}
}

func TestAdminSetPasswordErrors(t *testing.T) {
	// Missing database.
	code, _, stderr := runCLI(t, "admin", "set-password", "--data-dir", t.TempDir())
	if code != 4 || !strings.Contains(stderr, "does not exist") {
		t.Fatalf("missing database = %d %q", code, stderr)
	}

	// Weak password.
	dataDir := initTestDataDir(t, "initial admin password")
	setStdin(t, "short\n")
	code, _, stderr = runCLI(t, "admin", "set-password", "--data-dir", dataDir)
	if code != 3 || !strings.Contains(stderr, "password") {
		t.Fatalf("weak password = %d %q", code, stderr)
	}

	// No password on stdin.
	setStdin(t, "")
	code, _, stderr = runCLI(t, "admin", "set-password", "--data-dir", dataDir)
	if code != 2 || !strings.Contains(stderr, "no password") {
		t.Fatalf("empty stdin = %d %q", code, stderr)
	}
}

func TestAdminSetPasswordUsesEnvironment(t *testing.T) {
	dataDir := initTestDataDir(t, "initial admin password")
	setStdin(t, "another long admin password\n")
	var out, errOut strings.Builder
	code := run([]string{"admin", "set-password"}, &out, &errOut, []string{"SUBFUSION_DATA_DIR=" + dataDir})
	if code != 0 {
		t.Fatalf("env data dir = %d %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "updated") {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestSubscriptionTokenRotate(t *testing.T) {
	dataDir := initTestDataDir(t, "initial admin password")
	code, stdout, stderr := runCLI(t, "subscription-token", "rotate", "--data-dir", dataDir, "--json")
	if code != 0 {
		t.Fatalf("rotate = %d stderr=%q", code, stderr)
	}
	var rotated struct {
		Token string `json:"subscription_token"`
	}
	if err := json.Unmarshal([]byte(stdout), &rotated); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if len(rotated.Token) < 32 {
		t.Fatalf("token = %q", rotated.Token)
	}

	database, err := store.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer database.Close()
	settings, err := database.GetSettings(context.Background())
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if string(settings.SubscriptionToken) != rotated.Token {
		t.Fatalf("stored token does not match stdout token")
	}
}

func TestSubscriptionTokenRotateHumanOutput(t *testing.T) {
	dataDir := initTestDataDir(t, "initial admin password")
	code, stdout, stderr := runCLI(t, "subscription-token", "rotate", "--data-dir", dataDir)
	if code != 0 {
		t.Fatalf("rotate = %d %q", code, stderr)
	}
	token := strings.TrimSpace(stdout)
	if token == "" || strings.ContainsAny(token, " \t") {
		t.Fatalf("stdout token = %q", stdout)
	}
	if strings.Contains(stderr, token) {
		t.Fatalf("token leaked to stderr")
	}
}

func TestSubscriptionTokenMissingDatabase(t *testing.T) {
	code, _, stderr := runCLI(t, "subscription-token", "rotate", "--data-dir", t.TempDir())
	if code != 4 || !strings.Contains(stderr, "does not exist") {
		t.Fatalf("missing database = %d %q", code, stderr)
	}
}

func TestAdminHelpAndVersion(t *testing.T) {
	code, stdout, _ := runCLI(t, "admin", "--help")
	if code != 0 || !strings.Contains(stdout, "admin set-password") {
		t.Fatalf("admin --help = %d %q", code, stdout)
	}
	code, stdout, _ = runCLI(t, "subscription-token", "--version")
	if code != 0 || !strings.Contains(stdout, "subfusion") {
		t.Fatalf("subscription-token --version = %d %q", code, stdout)
	}
}

package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"subfusion/internal/domain"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	database, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return database
}

func TestMigrationCreatesSchemaAndPragmas(t *testing.T) {
	db := openTestDB(t)

	rows, err := db.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer rows.Close()
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("list tables: %v", err)
	}
	for _, want := range []string{
		"schema_migrations", "settings", "admin", "sessions", "sources", "routings",
		"routing_imports", "profiles", "current_configs", "provider_current",
		"ruleset_approved", "ruleset_pending", "fetch_cache",
	} {
		if !tables[want] {
			t.Errorf("table %q was not created", want)
		}
	}

	pragmas := []struct {
		query string
		want  string
	}{
		{"PRAGMA journal_mode", "wal"},
		{"PRAGMA foreign_keys", "1"},
		{"PRAGMA busy_timeout", "5000"},
		{"PRAGMA synchronous", "1"}, // NORMAL
	}
	for _, p := range pragmas {
		var got string
		if err := db.db.QueryRow(p.query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", p.query, err)
		}
		if !strings.EqualFold(got, p.want) {
			t.Errorf("%s = %q, want %q", p.query, got, p.want)
		}
	}

	// Migrate is idempotent.
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestMigrationRejectsNewerSchema(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(99, ?)`, formatTime(time.Now())); err != nil {
		t.Fatalf("insert future migration: %v", err)
	}
	if err := db.Migrate(context.Background()); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("Migrate() = %v, want ErrSchemaTooNew", err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	// An empty database yields the documented defaults.
	settings, err := db.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if settings.DefaultUserAgent != "clash-verge/v2.6.0" || settings.FetchTimeoutMS != 20000 ||
		settings.FetchConcurrency != 4 || settings.SessionTTLSeconds != 86400 {
		t.Fatalf("unexpected defaults: %+v", settings)
	}
	if settings.SubscriptionToken != "" || settings.PublicBaseURL != "" {
		t.Fatalf("unexpected token/base URL defaults: %+v", settings)
	}

	settings.PublicBaseURL = "https://sub.example.com"
	settings.DefaultHeaders = map[string]string{"X-Test": "yes"}
	settings.FetchConcurrency = 8
	settings.AllowPrivateSources = true
	settings.SubscriptionToken = "token-value"
	if err := db.PutSettings(ctx, settings); err != nil {
		t.Fatalf("PutSettings: %v", err)
	}
	got, err := db.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if got.PublicBaseURL != settings.PublicBaseURL || got.FetchConcurrency != 8 ||
		got.DefaultHeaders["X-Test"] != "yes" || !got.AllowPrivateSources ||
		got.SubscriptionToken != "token-value" {
		t.Fatalf("settings round trip mismatch: %+v", got)
	}

	// Invalid settings are rejected before touching the database.
	bad := domain.DefaultSettings()
	bad.FetchConcurrency = 0
	if err := db.PutSettings(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("PutSettings(invalid) = %v, want ErrInvalid", err)
	}

	// Corrupt stored values are reported, not silently defaulted.
	if _, err := db.db.Exec(`UPDATE settings SET value = '"not-an-int"' WHERE key = 'fetch_timeout_ms'`); err != nil {
		t.Fatalf("corrupt setting: %v", err)
	}
	if _, err := db.GetSettings(ctx); err == nil {
		t.Fatalf("GetSettings accepted corrupt value")
	}
}

func TestAdminPassword(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	if _, err := db.GetAdminPasswordHash(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAdminPasswordHash() = %v, want ErrNotFound", err)
	}
	if err := db.SetAdminPasswordHash(ctx, "argon2id-hash-1"); err != nil {
		t.Fatalf("SetAdminPasswordHash: %v", err)
	}
	hash, err := db.GetAdminPasswordHash(ctx)
	if err != nil || hash != "argon2id-hash-1" {
		t.Fatalf("GetAdminPasswordHash = %q, %v", hash, err)
	}
	if err := db.SetAdminPasswordHash(ctx, "argon2id-hash-2"); err != nil {
		t.Fatalf("SetAdminPasswordHash update: %v", err)
	}
	if hash, _ := db.GetAdminPasswordHash(ctx); hash != "argon2id-hash-2" {
		t.Fatalf("hash not updated: %q", hash)
	}
	if err := db.SetAdminPasswordHash(ctx, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty hash accepted: %v", err)
	}
}

func TestSessions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	valid := domain.Session{
		ID:        "session-1",
		TokenHash: domain.HashContent([]byte("token-1")),
		CSRFToken: "csrf-1",
		CreatedAt: now.Add(-time.Minute),
		ExpiresAt: now.Add(time.Hour),
	}
	expired := domain.Session{
		ID:        "session-2",
		TokenHash: domain.HashContent([]byte("token-2")),
		CSRFToken: "csrf-2",
		CreatedAt: now.Add(-2 * time.Hour),
		ExpiresAt: now.Add(-time.Hour),
	}
	for _, session := range []domain.Session{valid, expired} {
		if err := db.CreateSession(ctx, session); err != nil {
			t.Fatalf("CreateSession(%q): %v", session.ID, err)
		}
	}
	if err := db.CreateSession(ctx, domain.Session{ID: "broken"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateSession(broken) = %v, want ErrInvalid", err)
	}

	got, err := db.GetSessionByTokenHash(ctx, valid.TokenHash)
	if err != nil {
		t.Fatalf("GetSessionByTokenHash: %v", err)
	}
	if got.ID != valid.ID || got.CSRFToken != valid.CSRFToken || !got.ExpiresAt.Equal(valid.ExpiresAt) {
		t.Fatalf("session round trip mismatch: %+v", got)
	}
	if _, err := db.GetSessionByTokenHash(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session lookup = %v, want ErrNotFound", err)
	}

	if err := db.DeleteExpiredSessions(ctx, now); err != nil {
		t.Fatalf("DeleteExpiredSessions: %v", err)
	}
	if _, err := db.GetSessionByTokenHash(ctx, expired.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session not deleted: %v", err)
	}
	if _, err := db.GetSessionByTokenHash(ctx, valid.TokenHash); err != nil {
		t.Fatalf("valid session deleted: %v", err)
	}

	if err := db.DeleteSession(ctx, valid.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if err := db.DeleteSession(ctx, valid.ID); err != nil {
		t.Fatalf("DeleteSession twice should be idempotent: %v", err)
	}
	if _, err := db.GetSessionByTokenHash(ctx, valid.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session not deleted: %v", err)
	}

	for _, session := range []domain.Session{valid, expired} {
		if err := db.CreateSession(ctx, session); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}
	if err := db.DeleteAllSessions(ctx); err != nil {
		t.Fatalf("DeleteAllSessions: %v", err)
	}
	if _, err := db.GetSessionByTokenHash(ctx, valid.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session survived DeleteAllSessions")
	}
}

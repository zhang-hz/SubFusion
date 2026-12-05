package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"subfusion/internal/domain"
)

// settingsKeys lists every managed runtime setting in its public form. The
// settings table is a key/value store; values are JSON-encoded so strings,
// numbers, booleans and objects share one representation.
var settingsKeys = []string{
	"public_base_url",
	"default_user_agent",
	"default_headers",
	"fetch_timeout_ms",
	"fetch_max_body_bytes",
	"fetch_concurrency",
	"allow_private_sources",
	"github_mirror_prefix",
	"github_mirror_targets",
	"mihomo_binary",
	"mihomo_timeout_ms",
	"geodata_dir",
	"session_ttl_seconds",
	"subscription_token",
}

// GetSettings reads runtime settings, filling absent keys with their documented
// defaults. Corrupt known values are reported instead of silently falling back.
func (db *DB) GetSettings(ctx context.Context) (domain.Settings, error) {
	rows, err := db.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return domain.Settings{}, fmt.Errorf("store: read settings: %w", err)
	}
	defer rows.Close()

	raw := make(map[string]string, len(settingsKeys))
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return domain.Settings{}, fmt.Errorf("store: scan settings: %w", err)
		}
		raw[key] = value
	}
	if err := rows.Err(); err != nil {
		return domain.Settings{}, fmt.Errorf("store: read settings: %w", err)
	}

	defaults := domain.DefaultSettings()
	settings := defaults
	decode := func(key string, dst any) error {
		value, ok := raw[key]
		if !ok {
			return nil
		}
		if err := json.Unmarshal([]byte(value), dst); err != nil {
			return fmt.Errorf("store: decode setting %q: %w", key, err)
		}
		return nil
	}
	if err := errors.Join(
		decode("public_base_url", &settings.PublicBaseURL),
		decode("default_user_agent", &settings.DefaultUserAgent),
		decode("default_headers", &settings.DefaultHeaders),
		decode("fetch_timeout_ms", &settings.FetchTimeoutMS),
		decode("fetch_max_body_bytes", &settings.FetchMaxBodyBytes),
		decode("fetch_concurrency", &settings.FetchConcurrency),
		decode("allow_private_sources", &settings.AllowPrivateSources),
		decode("github_mirror_prefix", &settings.GitHubMirrorPrefix),
		decode("github_mirror_targets", &settings.GitHubMirrorTargets),
		decode("mihomo_binary", &settings.MihomoBinary),
		decode("mihomo_timeout_ms", &settings.MihomoTimeoutMS),
		decode("geodata_dir", &settings.GeodataDir),
		decode("session_ttl_seconds", &settings.SessionTTLSeconds),
		decode("subscription_token", &settings.SubscriptionToken),
	); err != nil {
		return domain.Settings{}, err
	}
	if settings.DefaultHeaders == nil {
		settings.DefaultHeaders = map[string]string{}
	}
	// A missing or null target list is a value from before the scope existed:
	// it means the built-in defaults, never "disabled".
	if settings.GitHubMirrorTargets == nil {
		settings.GitHubMirrorTargets = defaults.GitHubMirrorTargets
	}
	return settings, nil
}

// PutSettings validates and stores all managed runtime settings in one
// transaction.
func (db *DB) PutSettings(ctx context.Context, settings domain.Settings) error {
	if err := settings.Normalize(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := settings.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if settings.DefaultHeaders == nil {
		settings.DefaultHeaders = map[string]string{}
	}
	values := map[string]any{
		"public_base_url":       settings.PublicBaseURL,
		"default_user_agent":    settings.DefaultUserAgent,
		"default_headers":       settings.DefaultHeaders,
		"fetch_timeout_ms":      settings.FetchTimeoutMS,
		"fetch_max_body_bytes":  settings.FetchMaxBodyBytes,
		"fetch_concurrency":     settings.FetchConcurrency,
		"allow_private_sources": settings.AllowPrivateSources,
		"github_mirror_prefix":  settings.GitHubMirrorPrefix,
		"github_mirror_targets": settings.GitHubMirrorTargets,
		"mihomo_binary":         settings.MihomoBinary,
		"mihomo_timeout_ms":     settings.MihomoTimeoutMS,
		"geodata_dir":           settings.GeodataDir,
		"session_ttl_seconds":   settings.SessionTTLSeconds,
		"subscription_token":    settings.SubscriptionToken,
	}
	unlock := db.lockWriter()
	defer unlock()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin settings update: %w", err)
	}
	defer tx.Rollback()
	for _, key := range settingsKeys {
		encoded, err := json.Marshal(values[key])
		if err != nil {
			return fmt.Errorf("store: encode setting %q: %w", key, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO settings(key, value) VALUES(?, ?)
			 ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			key, string(encoded),
		); err != nil {
			return fmt.Errorf("store: write setting %q: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit settings update: %w", err)
	}
	return nil
}

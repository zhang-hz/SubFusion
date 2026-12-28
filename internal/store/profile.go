package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"subfusion/internal/domain"
)

const profileColumns = `id, name, source_ids, routing_id, base_yaml, dns_config, output_mode,
	provider_interval, provider_health_check, enabled, created_at, updated_at`

func normalizeProfile(profile domain.Profile) (domain.Profile, error) {
	if err := profile.Validate(); err != nil {
		return domain.Profile{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := maxBytes(fmt.Sprintf("profile %q base", profile.ID), []byte(profile.BaseYAML), MaxDefinitionBytes); err != nil {
		return domain.Profile{}, err
	}
	if err := maxBytes(fmt.Sprintf("profile %q DNS model", profile.ID), []byte(profile.DNSConfig), MaxDefinitionBytes); err != nil {
		return domain.Profile{}, err
	}
	if profile.OutputMode == domain.OutputModeProviders && profile.ProviderOptions.Interval == 0 {
		profile.ProviderOptions = domain.DefaultProviderOptions()
	}
	return profile, nil
}

// CreateProfile stores a profile and its ordered source subset. The referenced
// routing must exist; source existence and profile-level source ordering rules
// are validated by the application layer because source_ids is a JSON subset,
// not a relation.
func (db *DB) CreateProfile(ctx context.Context, profile domain.Profile) error {
	profile, err := normalizeProfile(profile)
	if err != nil {
		return err
	}
	if err := db.requireRouting(ctx, profile.RoutingID); err != nil {
		return err
	}
	sourceIDsJSON, err := json.Marshal(profile.SourceIDs)
	if err != nil {
		return fmt.Errorf("store: encode profile %q source_ids: %w", profile.ID, err)
	}
	now := db.nowUTC()
	if profile.CreatedAt.IsZero() {
		profile.CreatedAt = now
	}
	profile.UpdatedAt = now
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO profiles(id, name, source_ids, routing_id, base_yaml, dns_config, output_mode,
			provider_interval, provider_health_check, enabled, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		profile.ID, profile.Name, string(sourceIDsJSON), profile.RoutingID, profile.BaseYAML, profile.DNSConfig,
		profile.OutputMode, profile.ProviderOptions.Interval, boolInt(profile.ProviderOptions.HealthCheck),
		boolInt(profile.Enabled), formatTime(profile.CreatedAt), formatTime(profile.UpdatedAt),
	); err != nil {
		return fmt.Errorf("store: create profile %q: %w", profile.ID, err)
	}
	return nil
}

// GetProfile returns one profile.
func (db *DB) GetProfile(ctx context.Context, id string) (domain.Profile, error) {
	profile, err := scanProfileRow(db.db.QueryRowContext(ctx, `SELECT `+profileColumns+` FROM profiles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Profile{}, notFound("profile %q", id)
	}
	if err != nil {
		return domain.Profile{}, fmt.Errorf("store: read profile %q: %w", id, err)
	}
	return profile, nil
}

// ListProfiles returns every profile ordered by display name.
func (db *DB) ListProfiles(ctx context.Context) ([]domain.Profile, error) {
	rows, err := db.db.QueryContext(ctx, `SELECT `+profileColumns+` FROM profiles ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list profiles: %w", err)
	}
	defer rows.Close()
	profiles := []domain.Profile{}
	for rows.Next() {
		profile, err := scanProfileRow(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan profile: %w", err)
		}
		profiles = append(profiles, profile)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list profiles: %w", err)
	}
	return profiles, nil
}

// UpdateProfile replaces the mutable profile definition; the ID and creation
// time are immutable.
func (db *DB) UpdateProfile(ctx context.Context, profile domain.Profile) error {
	profile, err := normalizeProfile(profile)
	if err != nil {
		return err
	}
	if err := db.requireRouting(ctx, profile.RoutingID); err != nil {
		return err
	}
	sourceIDsJSON, err := json.Marshal(profile.SourceIDs)
	if err != nil {
		return fmt.Errorf("store: encode profile %q source_ids: %w", profile.ID, err)
	}
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx,
		`UPDATE profiles SET name=?, source_ids=?, routing_id=?, base_yaml=?, dns_config=?, output_mode=?,
			provider_interval=?, provider_health_check=?, enabled=?, updated_at=? WHERE id=?`,
		profile.Name, string(sourceIDsJSON), profile.RoutingID, profile.BaseYAML, profile.DNSConfig, profile.OutputMode,
		profile.ProviderOptions.Interval, boolInt(profile.ProviderOptions.HealthCheck),
		boolInt(profile.Enabled), formatTime(db.nowUTC()), profile.ID,
	)
	if err != nil {
		return fmt.Errorf("store: update profile %q: %w", profile.ID, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: update profile %q: %w", profile.ID, err)
	} else if affected == 0 {
		return notFound("profile %q", profile.ID)
	}
	return nil
}

// DeleteProfile deletes the profile; current_configs and provider_current rows
// are removed by the documented cascades.
func (db *DB) DeleteProfile(ctx context.Context, id string) error {
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete profile %q: %w", id, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: delete profile %q: %w", id, err)
	} else if affected == 0 {
		return notFound("profile %q", id)
	}
	return nil
}

// scanProfileRow decodes a profiles row, including provider_health_check.
func scanProfileRow(row rowScanner) (domain.Profile, error) {
	var (
		profile              domain.Profile
		sourceIDsJSON        string
		healthCheck          int
		enabled              int
		createdAt, updatedAt string
	)
	if err := row.Scan(
		&profile.ID, &profile.Name, &sourceIDsJSON, &profile.RoutingID, &profile.BaseYAML, &profile.DNSConfig,
		&profile.OutputMode, &profile.ProviderOptions.Interval, &healthCheck, &enabled,
		&createdAt, &updatedAt,
	); err != nil {
		return domain.Profile{}, err
	}
	if err := json.Unmarshal([]byte(sourceIDsJSON), &profile.SourceIDs); err != nil {
		return domain.Profile{}, fmt.Errorf("store: decode profile %q source_ids: %w", profile.ID, err)
	}
	if profile.SourceIDs == nil {
		profile.SourceIDs = []string{}
	}
	profile.ProviderOptions.HealthCheck = healthCheck != 0
	profile.Enabled = enabled != 0
	var err error
	if profile.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.Profile{}, err
	}
	if profile.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.Profile{}, err
	}
	return profile, nil
}

// requireRouting reports a missing routing reference before SQLite's foreign
// key constraint would surface as an opaque driver error.
func (db *DB) requireRouting(ctx context.Context, routingID string) error {
	var one int
	err := db.db.QueryRowContext(ctx, `SELECT 1 FROM routings WHERE id = ?`, routingID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("routing %q", routingID)
	}
	if err != nil {
		return fmt.Errorf("store: check routing %q: %w", routingID, err)
	}
	return nil
}

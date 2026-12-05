package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"subfusion/internal/domain"
)

// GetCurrentConfig returns the served configuration of a profile. A profile
// without a published configuration reports ErrNotFound; the subscription
// endpoint turns that into 503.
func (db *DB) GetCurrentConfig(ctx context.Context, profileID string) (domain.CurrentConfig, error) {
	var (
		current     domain.CurrentConfig
		diagnostics string
		stale       int
		updatedAt   string
	)
	err := db.db.QueryRowContext(ctx,
		`SELECT generation, config_yaml, status, diagnostics, stale, updated_at
		 FROM current_configs WHERE profile_id = ?`, profileID,
	).Scan(&current.Generation, &current.ConfigYAML, &current.Status, &diagnostics, &stale, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CurrentConfig{}, notFound("current config of profile %q", profileID)
	}
	if err != nil {
		return domain.CurrentConfig{}, fmt.Errorf("store: read current config of profile %q: %w", profileID, err)
	}
	current.ProfileID = profileID
	current.Stale = stale != 0
	if err := json.Unmarshal([]byte(diagnostics), &current.Diagnostics); err != nil {
		return domain.CurrentConfig{}, fmt.Errorf("store: decode diagnostics of profile %q: %w", profileID, err)
	}
	if current.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.CurrentConfig{}, err
	}
	return current, nil
}

// GetProviderCurrent returns one provider document of the given generation.
// Missing rows cover both "unknown profile/source" and "stale generation"; the
// HTTP layer maps them to 404 without leaking which case applies.
func (db *DB) GetProviderCurrent(ctx context.Context, profileID string, generation domain.Generation, sourceID string) (domain.ProviderCurrent, error) {
	var provider domain.ProviderCurrent
	err := db.db.QueryRowContext(ctx,
		`SELECT provider_yaml, content_hash FROM provider_current
		 WHERE profile_id = ? AND generation = ? AND source_id = ?`,
		profileID, string(generation), sourceID,
	).Scan(&provider.ProviderYAML, &provider.ContentHash)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ProviderCurrent{}, notFound("provider of profile %q generation %q source %q", profileID, generation, sourceID)
	}
	if err != nil {
		return domain.ProviderCurrent{}, fmt.Errorf("store: read provider of profile %q source %q: %w", profileID, sourceID, err)
	}
	provider.ProfileID = profileID
	provider.Generation = generation
	provider.SourceID = sourceID
	return provider, nil
}

// ReplaceCurrentConfig publishes a validated configuration together with its
// provider documents in one transaction. The old generation's provider rows
// are removed in the same transaction, so readers never observe a mixed
// generation. Candidate generation and validation happen outside this call; no
// network I/O or subprocess runs here.
func (db *DB) ReplaceCurrentConfig(ctx context.Context, current domain.CurrentConfig, providers []domain.ProviderCurrent) error {
	if current.ProfileID == "" {
		return fmt.Errorf("%w: current config profile id is required", ErrInvalid)
	}
	if current.Generation == "" {
		return fmt.Errorf("%w: current config generation is required", ErrInvalid)
	}
	if current.Status != domain.ConfigStatusPublished {
		return fmt.Errorf("%w: current config status %q is not publishable", ErrInvalid, current.Status)
	}
	if err := maxBytes(fmt.Sprintf("current config of profile %q", current.ProfileID), current.ConfigYAML, MaxConfigBytes); err != nil {
		return err
	}
	diagnosticsJSON, err := json.Marshal(current.Diagnostics)
	if err != nil {
		return fmt.Errorf("store: encode diagnostics of profile %q: %w", current.ProfileID, err)
	}

	seen := make(map[string]struct{}, len(providers))
	for i, provider := range providers {
		if provider.ProfileID != "" && provider.ProfileID != current.ProfileID {
			return fmt.Errorf("%w: provider[%d] belongs to profile %q, want %q", ErrInvalid, i, provider.ProfileID, current.ProfileID)
		}
		if provider.Generation != current.Generation {
			return fmt.Errorf("%w: provider[%d] generation %q does not match current generation %q", ErrInvalid, i, provider.Generation, current.Generation)
		}
		if provider.SourceID == "" {
			return fmt.Errorf("%w: provider[%d] source id is required", ErrInvalid, i)
		}
		if _, dup := seen[provider.SourceID]; dup {
			return fmt.Errorf("%w: provider source %q appears more than once", ErrInvalid, provider.SourceID)
		}
		seen[provider.SourceID] = struct{}{}
		if err := maxBytes(fmt.Sprintf("provider of source %q", provider.SourceID), provider.ProviderYAML, MaxProviderBytes); err != nil {
			return err
		}
		if provider.ContentHash == "" {
			providers[i].ContentHash = domain.HashContent(provider.ProviderYAML)
		} else if provider.ContentHash != domain.HashContent(provider.ProviderYAML) {
			return fmt.Errorf("%w: provider source %q content hash does not match its content", ErrInvalid, provider.SourceID)
		}
	}

	now := formatTime(db.nowUTC())
	// The bounded read (profile existence) and the write below form one
	// transaction; holding the process write lock across it keeps a concurrent
	// writer from invalidating the read snapshot between the two steps.
	unlock := db.lockWriter()
	defer unlock()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin current config replace: %w", err)
	}
	defer tx.Rollback()

	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM profiles WHERE id = ?`, current.ProfileID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("profile %q", current.ProfileID)
	}
	if err != nil {
		return fmt.Errorf("store: check profile %q: %w", current.ProfileID, err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO current_configs(profile_id, generation, config_yaml, status, diagnostics, stale, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(profile_id) DO UPDATE SET
			generation=excluded.generation,
			config_yaml=excluded.config_yaml,
			status=excluded.status,
			diagnostics=excluded.diagnostics,
			stale=excluded.stale,
			updated_at=excluded.updated_at`,
		current.ProfileID, string(current.Generation), string(current.ConfigYAML), string(current.Status),
		string(diagnosticsJSON), boolInt(current.Stale), now,
	); err != nil {
		return fmt.Errorf("store: write current config of profile %q: %w", current.ProfileID, err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM provider_current WHERE profile_id = ? AND generation <> ?`,
		current.ProfileID, string(current.Generation),
	); err != nil {
		return fmt.Errorf("store: drop old provider generation of profile %q: %w", current.ProfileID, err)
	}
	for _, provider := range providers {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO provider_current(profile_id, source_id, generation, provider_yaml, content_hash)
			 VALUES(?, ?, ?, ?, ?)
			 ON CONFLICT(profile_id, source_id) DO UPDATE SET
				generation=excluded.generation,
				provider_yaml=excluded.provider_yaml,
				content_hash=excluded.content_hash`,
			current.ProfileID, provider.SourceID, string(current.Generation),
			string(provider.ProviderYAML), provider.ContentHash,
		); err != nil {
			return fmt.Errorf("store: write provider of profile %q source %q: %w", current.ProfileID, provider.SourceID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit current config of profile %q: %w", current.ProfileID, err)
	}
	return nil
}

// SetCurrentConfigStale marks the stored configuration of one profile as stale
// (or fresh again). A failed refresh uses this to record that the served
// generation no longer matches the latest upstream state; profiles without a
// current configuration report ErrNotFound and are left untouched.
func (db *DB) SetCurrentConfigStale(ctx context.Context, profileID string, stale bool) error {
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx,
		`UPDATE current_configs SET stale = ? WHERE profile_id = ?`, boolInt(stale), profileID,
	)
	if err != nil {
		return fmt.Errorf("store: mark current config of profile %q stale: %w", profileID, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: mark current config of profile %q stale: %w", profileID, err)
	} else if affected == 0 {
		return notFound("current config of profile %q", profileID)
	}
	return nil
}

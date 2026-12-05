package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"subfusion/internal/domain"
)

const routingColumns = `id, name, model_yaml, import_meta, created_at, updated_at`

func scanRouting(row rowScanner) (domain.RoutingRecord, error) {
	var (
		routing              domain.RoutingRecord
		createdAt, updatedAt string
	)
	if err := row.Scan(&routing.ID, &routing.Name, &routing.ModelYAML, &routing.ImportMeta, &createdAt, &updatedAt); err != nil {
		return domain.RoutingRecord{}, err
	}
	var err error
	if routing.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.RoutingRecord{}, err
	}
	if routing.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.RoutingRecord{}, err
	}
	return routing, nil
}

// validRoutingID validates the identifier shared by routing create and replace.
func validRoutingID(id string) error {
	if !domain.ValidID(id) {
		return fmt.Errorf("%w: routing id %q does not match the identifier format", ErrInvalid, id)
	}
	return nil
}

// validRoutingModel validates the native routing YAML body and its size limit.
func validRoutingModel(id, modelYAML string) error {
	if strings.TrimSpace(modelYAML) == "" {
		return fmt.Errorf("%w: routing %q model must not be empty", ErrInvalid, id)
	}
	if err := maxBytes(fmt.Sprintf("routing %q model", id), []byte(modelYAML), MaxDefinitionBytes); err != nil {
		return err
	}
	return nil
}

// validRoutingImportMeta validates the opaque JSON import metadata.
func validRoutingImportMeta(id, importMeta string) error {
	if importMeta != "" && !json.Valid([]byte(importMeta)) {
		return fmt.Errorf("%w: routing %q import_meta is not valid JSON", ErrInvalid, id)
	}
	return nil
}

func validRouting(routing domain.RoutingRecord) error {
	if err := validRoutingID(routing.ID); err != nil {
		return err
	}
	if strings.TrimSpace(routing.Name) == "" {
		return fmt.Errorf("%w: routing %q name must not be empty", ErrInvalid, routing.ID)
	}
	if err := validRoutingModel(routing.ID, routing.ModelYAML); err != nil {
		return err
	}
	return validRoutingImportMeta(routing.ID, routing.ImportMeta)
}

// CreateRouting stores the native routing YAML document.
func (db *DB) CreateRouting(ctx context.Context, routing domain.RoutingRecord) error {
	if err := validRouting(routing); err != nil {
		return err
	}
	now := db.nowUTC()
	if routing.CreatedAt.IsZero() {
		routing.CreatedAt = now
	}
	routing.UpdatedAt = now
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO routings(id, name, model_yaml, import_meta, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?)`,
		routing.ID, routing.Name, routing.ModelYAML, routing.ImportMeta,
		formatTime(routing.CreatedAt), formatTime(routing.UpdatedAt),
	); err != nil {
		return fmt.Errorf("store: create routing %q: %w", routing.ID, err)
	}
	return nil
}

// GetRouting returns one routing including its model YAML.
func (db *DB) GetRouting(ctx context.Context, id string) (domain.RoutingRecord, error) {
	routing, err := scanRouting(db.db.QueryRowContext(ctx, `SELECT `+routingColumns+` FROM routings WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RoutingRecord{}, notFound("routing %q", id)
	}
	if err != nil {
		return domain.RoutingRecord{}, fmt.Errorf("store: read routing %q: %w", id, err)
	}
	return routing, nil
}

// ListRoutings returns every routing ordered by display name.
func (db *DB) ListRoutings(ctx context.Context) ([]domain.RoutingRecord, error) {
	rows, err := db.db.QueryContext(ctx, `SELECT `+routingColumns+` FROM routings ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list routings: %w", err)
	}
	defer rows.Close()
	routings := []domain.RoutingRecord{}
	for rows.Next() {
		routing, err := scanRouting(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan routing: %w", err)
		}
		routings = append(routings, routing)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list routings: %w", err)
	}
	return routings, nil
}

// UpdateRouting replaces name, model and import metadata; the ID and creation
// time are immutable.
func (db *DB) UpdateRouting(ctx context.Context, routing domain.RoutingRecord) error {
	if err := validRouting(routing); err != nil {
		return err
	}
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx,
		`UPDATE routings SET name=?, model_yaml=?, import_meta=?, updated_at=? WHERE id=?`,
		routing.Name, routing.ModelYAML, routing.ImportMeta, formatTime(db.nowUTC()), routing.ID,
	)
	if err != nil {
		return fmt.Errorf("store: update routing %q: %w", routing.ID, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: update routing %q: %w", routing.ID, err)
	} else if affected == 0 {
		return notFound("routing %q", routing.ID)
	}
	return nil
}

// ReplaceRoutingModel replaces the model and import metadata of one existing
// routing in place. The single UPDATE statement is atomic and only touches
// model_yaml/import_meta/updated_at, so the id, name and creation time are
// preserved and a failed replace never leaves a partially updated row.
func (db *DB) ReplaceRoutingModel(ctx context.Context, id, modelYAML, importMeta string) error {
	if err := validRoutingID(id); err != nil {
		return err
	}
	if err := validRoutingModel(id, modelYAML); err != nil {
		return err
	}
	if err := validRoutingImportMeta(id, importMeta); err != nil {
		return err
	}
	unlock := db.lockWriter()
	defer unlock()
	result, err := db.db.ExecContext(ctx,
		`UPDATE routings SET model_yaml=?, import_meta=?, updated_at=? WHERE id=?`,
		modelYAML, importMeta, formatTime(db.nowUTC()), id,
	)
	if err != nil {
		return fmt.Errorf("store: replace routing %q: %w", id, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: replace routing %q: %w", id, err)
	} else if affected == 0 {
		return notFound("routing %q", id)
	}
	return nil
}

// DeleteRouting deletes a routing and its import rows. Profiles referencing the
// routing block the deletion.
func (db *DB) DeleteRouting(ctx context.Context, id string) error {
	// The reference check and the delete form one write decision: the process
	// write lock keeps a concurrent profile write from adding a reference between
	// the check and the delete.
	unlock := db.lockWriter()
	defer unlock()
	using, err := db.ProfilesUsingRouting(ctx, id)
	if err != nil {
		return err
	}
	if len(using) > 0 {
		return fmt.Errorf("%w: routing %q is used by profile(s) %s", ErrReferenced, id, strings.Join(using, ", "))
	}
	result, err := db.db.ExecContext(ctx, `DELETE FROM routings WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete routing %q: %w", id, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("store: delete routing %q: %w", id, err)
	} else if affected == 0 {
		return notFound("routing %q", id)
	}
	return nil
}

// ProfilesUsingRouting lists profiles that reference the routing; the admin API
// turns a non-empty result into 409.
func (db *DB) ProfilesUsingRouting(ctx context.Context, routingID string) ([]string, error) {
	rows, err := db.db.QueryContext(ctx, `SELECT id FROM profiles WHERE routing_id = ? ORDER BY id`, routingID)
	if err != nil {
		return nil, fmt.Errorf("store: profiles using routing %q: %w", routingID, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: scan profile id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: profiles using routing %q: %w", routingID, err)
	}
	return ids, nil
}

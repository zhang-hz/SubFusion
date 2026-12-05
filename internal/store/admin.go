package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Admin account helpers live here so the single-admin invariant is visible in
// one place.

// GetAdminPasswordHash returns the stored Argon2id password hash.
func (db *DB) GetAdminPasswordHash(ctx context.Context) (string, error) {
	var hash string
	err := db.db.QueryRowContext(ctx, `SELECT password_hash FROM admin WHERE id = 1`).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", notFound("admin account")
	}
	if err != nil {
		return "", fmt.Errorf("store: read admin password: %w", err)
	}
	return hash, nil
}

// SetAdminPasswordHash stores the Argon2id password hash of the single admin
// account, creating the account when it is absent.
func (db *DB) SetAdminPasswordHash(ctx context.Context, hash string) error {
	if hash == "" {
		return fmt.Errorf("%w: admin password hash must not be empty", ErrInvalid)
	}
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx,
		`INSERT INTO admin(id, password_hash, updated_at) VALUES(1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET password_hash=excluded.password_hash, updated_at=excluded.updated_at`,
		hash, formatTime(db.nowUTC()),
	); err != nil {
		return fmt.Errorf("store: write admin password: %w", err)
	}
	return nil
}
